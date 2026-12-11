package vm

import (
	"bufio"
	"context"
	cryptorand "crypto/rand"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net"
	"net/http"
	"net/textproto"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

// The server of std.http is split in two. Go accepts the connections and
// reads the requests, each in its own goroutine, and queues them; the
// program takes them one at a time (accept), works out the answers, in a
// task each if it wants to work on several at once, and hands each back
// under the number of its request (respondTo).
//
// Closing (shut) is graceful: nothing more is taken, a request still
// waiting to be taken is answered 503, and the requests the program has
// taken are answered by it before the server goes, for closeWithin at
// most. What is still unanswered then is answered 503.

// exchange is one request waiting for its answer.
type exchange struct {
	request []string
	answer  chan answer
}

type answer struct {
	status  int
	headers []string // name, value, name, value, ...
	body    string
}

type httpServer struct {
	server   *http.Server
	port     int
	waiting  chan *exchange
	closed   chan struct{}       // closed by shut: nothing more is taken
	abandon  chan struct{}       // closed when shut stops waiting for answers
	accepted map[int64]*exchange // by number, until answered
	last     int64
	isClosed bool
}

// maxBody is the most a request or a response body may weigh.
const maxBody = 32 << 20

// closeWithin is how long closing a server waits for the program to
// answer the requests it has taken.
const closeWithin = 10 * time.Second

func (s *httpServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
	if err != nil {
		plainText(w, http.StatusRequestEntityTooLarge, "the request is too large")
		return
	}
	request := []string{r.Method, r.URL.Path, r.URL.RawQuery, string(body), r.RemoteAddr}
	request = append(request, headerPairs(r.Header)...)

	waiting := &exchange{request: request, answer: make(chan answer, 1)}
	select {
	case s.waiting <- waiting:
	case <-s.closed:
		plainText(w, http.StatusServiceUnavailable, closing)
		return
	}
	// Taken: the program answers it, closing or not, unless closing has
	// waited long enough
	select {
	case reply := <-waiting.answer:
		for i := 0; i+1 < len(reply.headers); i += 2 {
			w.Header().Set(reply.headers[i], reply.headers[i+1])
		}
		w.WriteHeader(reply.status)
		io.WriteString(w, reply.body)
	case <-s.abandon:
		plainText(w, http.StatusServiceUnavailable, closing)
	}
}

// closing is the answer of a server that is closing.
const closing = "the server is closing"

// plainText answers with a status and a text, as it is: http.Error would
// add a line end to it.
func plainText(w http.ResponseWriter, status int, text string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	io.WriteString(w, text)
}

// headerPairs lists headers as name, value, name, value, with the names
// in lower case and sorted, and the values of a repeated header joined.
func headerPairs(header http.Header) []string {
	names := make([]string, 0, len(header))
	for name := range header {
		names = append(names, name)
	}
	sort.Strings(names)
	pairs := make([]string, 0, 2*len(names))
	for _, name := range names {
		pairs = append(pairs, strings.ToLower(name), strings.Join(header[name], ", "))
	}
	return pairs
}

// kindOfNetworkError names why a request got no answer, for std.http to
// turn into its ErrorKind.
func kindOfNetworkError(err error) string {
	var dns *net.DNSError
	var network net.Error
	var address *url.Error
	switch {
	case errors.As(err, &dns):
		return "unknown host"
	case errors.As(err, &network) && network.Timeout():
		return "timeout"
	case refusedConnection(err):
		return "refused"
	case errors.As(err, &address) && address.Op == "parse":
		return "bad url"
	}
	return "other"
}

func (vm *VM) httpServerOf(args []Value) (*httpServer, error) {
	id, err := argInt(args, 0)
	if err != nil {
		return nil, err
	}
	server, ok := vm.servers[id]
	if !ok {
		return nil, fmt.Errorf("there is no server %d", id)
	}
	return server, nil
}

func init() {
	registerNatives("std.http",
		// Sends a request and waits for the answer: the status, the body,
		// then the headers as name, value, name, value. Null if there was
		// no answer, the reason being kept.
		//
		// What is sent is the body, or the file at `file` read as it goes,
		// or the form `parts` (kind, name, value or path, content type, for
		// each part). With `saveTo`, the body of an answer that went well is
		// written to that file rather than given, however large; the body
		// of any other answer is given, to say what went wrong.
		native{"transfer", 8, func(vm *VM, args []Value) (Value, error) {
			saveTo, err := argString(args, 6)
			if err != nil {
				return NewNull(), err
			}
			timeout, err := argInt(args, 7)
			if err != nil {
				return NewNull(), err
			}
			request, done, kind, reason, err := newRequest(args)
			if err != nil {
				return NewNull(), err
			}
			if request == nil {
				return vm.refused(kind, reason)
			}
			defer done()

			// Other tasks go on while the answer is on its way
			client := &http.Client{Timeout: time.Duration(timeout) * time.Millisecond}
			var answer []string
			gone := vm.blocking(func() {
				response, err := client.Do(request)
				if err != nil {
					kind, reason = noAnswerOf(err)
					return
				}
				defer response.Body.Close()
				text := ""
				if saveTo != "" && response.StatusCode >= 200 && response.StatusCode < 300 {
					if err := saveBody(response.Body, saveTo); err != nil {
						kind, reason = kindOfNetworkError(err), err.Error()
						return
					}
				} else {
					read, err := io.ReadAll(io.LimitReader(response.Body, maxBody))
					if err != nil {
						kind, reason = kindOfNetworkError(err), err.Error()
						return
					}
					text = string(read)
				}
				answer = append([]string{strconv.Itoa(response.StatusCode), text}, headerPairs(response.Header)...)
			})
			if gone != nil {
				return NewNull(), gone
			}
			if answer == nil {
				return vm.refused(kind, reason)
			}
			return vm.newStringArray(answer)
		}},

		// Sends a request as transfer does and gives the answer as soon as
		// its headers have come, its body left to be read as it comes: the
		// stream's number, the status, then the headers as name, value. Null
		// if there was no answer, the reason being kept. The timeout is how
		// long to wait for the headers, then for each line.
		native{"openStream", 7, func(vm *VM, args []Value) (Value, error) {
			timeout, err := argInt(args, 6)
			if err != nil {
				return NewNull(), err
			}
			request, done, kind, reason, err := newRequest(args)
			if err != nil {
				return NewNull(), err
			}
			if request == nil {
				return vm.refused(kind, reason)
			}
			stream := newHTTPStream(time.Duration(timeout)*time.Millisecond, done)
			request = request.WithContext(stream.ctx)

			var response *http.Response
			gone := vm.blocking(func() {
				stream.timer.Reset(stream.timeout)
				response, err = http.DefaultClient.Do(request)
				stream.timer.Stop()
				if err != nil {
					kind, reason = noAnswerOf(err)
					if stream.timedOut.Load() {
						kind, reason = "timeout", "no answer came in time"
					}
				}
			})
			if gone != nil || response == nil {
				stream.close()
				if gone != nil {
					return NewNull(), gone
				}
				return vm.refused(kind, reason)
			}
			stream.body = response.Body
			stream.reader = bufio.NewReader(response.Body)

			if vm.streams == nil {
				vm.streams = map[int64]*httpStream{}
			}
			vm.lastStream++
			vm.streams[vm.lastStream] = stream
			head := []string{strconv.FormatInt(vm.lastStream, 10), strconv.Itoa(response.StatusCode)}
			return vm.newStringArray(append(head, headerPairs(response.Header)...))
		}},
		// The next line of a stream's body, without its end (\n, \r\n or
		// \r), in an array of one; an empty array at the end of the body,
		// which closes the stream. Null if the body could not be read, the
		// reason being kept. Other tasks go on while it waits.
		native{"streamLine", 1, func(vm *VM, args []Value) (Value, error) {
			stream, id, err := vm.httpStreamOf(args)
			if err != nil {
				return NewNull(), err
			}
			var line string
			var ended bool
			gone := vm.blocking(func() {
				line, ended, err = stream.line()
			})
			if gone != nil {
				return NewNull(), gone
			}
			if err != nil {
				vm.closeStream(id)
				return vm.refused(stream.failure(err))
			}
			if ended {
				vm.closeStream(id)
				return vm.newStringArray(nil)
			}
			return vm.newStringArray([]string{line})
		}},
		// What is left of a stream's body, 32 MB at most, then closes it.
		// Null if it could not be read, the reason being kept.
		native{"streamRest", 1, func(vm *VM, args []Value) (Value, error) {
			stream, id, err := vm.httpStreamOf(args)
			if err != nil {
				return NewNull(), err
			}
			defer vm.closeStream(id)
			var read []byte
			gone := vm.blocking(func() {
				stream.timer.Reset(stream.timeout)
				read, err = io.ReadAll(io.LimitReader(stream.reader, maxBody))
				stream.timer.Stop()
			})
			if gone != nil {
				return NewNull(), gone
			}
			if err != nil {
				return vm.refused(stream.failure(err))
			}
			return vm.newString(string(read))
		}},
		// Closes a stream: what is left of its body is not read. Closing
		// one that is closed does nothing.
		native{"streamClose", 1, func(vm *VM, args []Value) (Value, error) {
			id, err := argInt(args, 0)
			if err != nil {
				return NewNull(), err
			}
			vm.closeStream(id)
			return NewNull(), nil
		}},

		// Starts listening on a port of an address of this machine, an IP
		// or a name: 127.0.0.1 for this machine only, 0.0.0.0 or :: for
		// every interface. Port 0 lets the system choose one. Gives the
		// server's number, its port and the IP it listens on, or null.
		native{"open", 2, func(vm *VM, args []Value) (Value, error) {
			port, err := argInt(args, 0)
			if err != nil {
				return NewNull(), err
			}
			host, err := argString(args, 1)
			if err != nil {
				return NewNull(), err
			}
			// An empty host would be every interface to Go: never by mistake
			if reason := badHost(host); reason != "" {
				return vm.refused("bad url", reason)
			}
			// An IP listens on its own network: 0.0.0.0 is IPv4 and says so,
			// where Go would take it for every interface of both
			network := "tcp"
			if ip := net.ParseIP(host); ip != nil && ip.To4() != nil {
				network = "tcp4"
			} else if ip != nil {
				network = "tcp6"
			}
			listener, err := net.Listen(network, net.JoinHostPort(host, strconv.FormatInt(port, 10)))
			if err != nil {
				if addressInUse(err) {
					return vm.refused("in use", "the port is taken")
				}
				var notFound *net.DNSError
				if errors.As(err, &notFound) {
					return vm.refused("unknown host", fmt.Sprintf("no machine is called %q", host))
				}
				var wrapped *net.OpError
				reason := err.Error()
				if errors.As(err, &wrapped) {
					reason = wrapped.Err.Error()
				}
				return vm.refused("other", reason)
			}
			address := listener.Addr().(*net.TCPAddr)
			server := &httpServer{
				port:     address.Port,
				waiting:  make(chan *exchange),
				accepted: map[int64]*exchange{},
				closed:   make(chan struct{}),
				abandon:  make(chan struct{}),
			}
			server.server = &http.Server{Handler: server}
			go server.server.Serve(listener)

			if vm.servers == nil {
				vm.servers = map[int64]*httpServer{}
			}
			vm.lastServer++
			vm.servers[vm.lastServer] = server
			return vm.newStringArray([]string{strconv.FormatInt(vm.lastServer, 10), strconv.Itoa(server.port), address.IP.String()})
		}},
		// The next request: its number, its method, path, query, body and
		// sender, then its headers. Waits for one, at most `timeout`
		// milliseconds if that is not 0, while other tasks go on. Null if
		// none came, or the server is closed.
		native{"accept", 2, func(vm *VM, args []Value) (Value, error) {
			server, err := vm.httpServerOf(args)
			if err != nil {
				return NewNull(), err
			}
			timeout, err := argInt(args, 1)
			if err != nil {
				return NewNull(), err
			}
			var limit <-chan time.Time
			if timeout > 0 {
				limit = time.After(time.Duration(timeout) * time.Millisecond)
			}
			var next *exchange
			quit := vm.sched.quit
			if gone := vm.blocking(func() {
				select {
				case next = <-server.waiting:
				case <-limit:
				case <-server.closed:
				case <-quit:
				}
			}); gone != nil {
				return NewNull(), gone
			}
			if next == nil {
				return NewNull(), nil
			}
			if server.isClosed {
				// Closed while this one came in: it is not taken
				next.answer <- answer{status: http.StatusServiceUnavailable, headers: []string{"Content-Type", "text/plain; charset=utf-8"}, body: closing}
				return NewNull(), nil
			}
			server.last++
			server.accepted[server.last] = next
			return vm.newStringArray(append([]string{strconv.FormatInt(server.last, 10)}, next.request...))
		}},
		// Answers a request accept gave, named by its number
		native{"respondTo", 5, func(vm *VM, args []Value) (Value, error) {
			server, err := vm.httpServerOf(args)
			if err != nil {
				return NewNull(), err
			}
			request, err := argInt(args, 1)
			if err != nil {
				return NewNull(), err
			}
			status, err := argInt(args, 2)
			if err != nil {
				return NewNull(), err
			}
			headers, err := argStrings(args, 3)
			if err != nil {
				return NewNull(), err
			}
			body, err := argString(args, 4)
			if err != nil {
				return NewNull(), err
			}
			asked, ok := server.accepted[request]
			if !ok {
				return NewNull(), errors.New("there is no request to answer, or it has been answered already")
			}
			if status < 100 || status > 599 {
				return NewNull(), fmt.Errorf("%d is not a status a server can answer with", status)
			}
			delete(server.accepted, request)
			asked.answer <- answer{status: int(status), headers: headers, body: body}
			return NewNull(), nil
		}},
		native{"shut", 1, func(vm *VM, args []Value) (Value, error) {
			server, err := vm.httpServerOf(args)
			if err != nil {
				return NewNull(), err
			}
			if server.isClosed {
				return NewNull(), nil
			}
			server.isClosed = true
			close(server.closed)

			// The tasks answering the requests taken go on meanwhile;
			// Shutdown returns once every answer has reached its sender
			quit := vm.sched.quit
			gone := vm.blocking(func() {
				done := make(chan struct{})
				go func() {
					ctx, cancel := context.WithTimeout(context.Background(), closeWithin)
					defer cancel()
					if server.server.Shutdown(ctx) != nil {
						// Waited long enough: what is left is answered 503
						close(server.abandon)
						ctx, cancel := context.WithTimeout(context.Background(), time.Second)
						defer cancel()
						server.server.Shutdown(ctx)
					}
					close(done)
				}()
				select {
				case <-done:
				case <-quit:
				}
			})
			server.server.Close()
			return NewNull(), gone
		}},
		// The type of a file's content, from its extension: "text/css;
		// charset=utf-8" for a.css
		native{"contentType", 1, func(vm *VM, args []Value) (Value, error) {
			name, err := argString(args, 0)
			if err != nil {
				return NewNull(), err
			}
			if kind := mime.TypeByExtension(filepath.Ext(name)); kind != "" {
				return vm.newString(kind)
			}
			return vm.newString("application/octet-stream")
		}},
		problemNative,
	)
}

// badHost says why a host cannot be listened on, or "" if it may be: an
// IP, or a name of letters, digits, dots, hyphens and underscores.
func badHost(host string) string {
	if host == "" {
		return "the host is empty: 127.0.0.1 is this machine only, 0.0.0.0 every interface"
	}
	if net.ParseIP(host) != nil {
		return ""
	}
	for _, c := range host {
		ok := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '.' || c == '-' || c == '_'
		if !ok {
			return fmt.Sprintf("%q is not a host: an IP such as 0.0.0.0 or a name is", host)
		}
	}
	return ""
}

// A part of a form sent as multipart/form-data: a value, or a file read
// from the disk as it is sent.
type formPart struct {
	file        bool
	name        string
	value       string // the value, or the path of the file
	contentType string
}

// formParts reads the parts std.http gives: kind, name, value, content
// type, for each part.
func formParts(flat []string) ([]formPart, error) {
	if len(flat)%4 != 0 {
		return nil, fmt.Errorf("the parts of a form come in fours, got %d texts", len(flat))
	}
	parts := make([]formPart, 0, len(flat)/4)
	for i := 0; i < len(flat); i += 4 {
		parts = append(parts, formPart{file: flat[i] == "file", name: flat[i+1], value: flat[i+2], contentType: flat[i+3]})
	}
	return parts, nil
}

// writeForm writes a form with its boundary. With sizes only, a file is
// counted rather than read: what it gives is then the length of the body
// the same call writes with the files, which servers that refuse a body
// of unknown length need to be told first.
func writeForm(w io.Writer, boundary string, parts []formPart, sizesOnly bool) error {
	form := multipart.NewWriter(w)
	if err := form.SetBoundary(boundary); err != nil {
		return err
	}
	for _, part := range parts {
		if !part.file {
			if err := form.WriteField(part.name, part.value); err != nil {
				return err
			}
			continue
		}
		header := make(textproto.MIMEHeader)
		header.Set("Content-Disposition", fmt.Sprintf(`form-data; name="%s"; filename="%s"`,
			quoteEscaper.Replace(part.name), quoteEscaper.Replace(filepath.Base(part.value))))
		contentType := part.contentType
		if contentType == "" {
			contentType = typeOfFile(part.value)
		}
		header.Set("Content-Type", contentType)
		into, err := form.CreatePart(header)
		if err != nil {
			return err
		}
		if sizesOnly {
			info, err := os.Stat(part.value)
			if err != nil {
				return err
			}
			if counter, ok := w.(*byteCounter); ok {
				counter.n += info.Size()
			}
			continue
		}
		file, err := os.Open(part.value)
		if err != nil {
			return err
		}
		_, err = io.Copy(into, file)
		file.Close()
		if err != nil {
			return err
		}
	}
	return form.Close()
}

var quoteEscaper = strings.NewReplacer("\\", "\\\\", `"`, "\\\"")

// byteCounter counts what is written to it.
type byteCounter struct{ n int64 }

func (c *byteCounter) Write(p []byte) (int, error) {
	c.n += int64(len(p))
	return len(p), nil
}

// typeOfFile is what a file's name says it holds, or bytes.
func typeOfFile(path string) string {
	if t := mime.TypeByExtension(filepath.Ext(path)); t != "" {
		return t
	}
	return "application/octet-stream"
}

// requestBody is what a request sends: a text, a file read as it goes, or
// a form, and its length, -1 when unknown.
func requestBody(body, file string, parts []formPart) (io.Reader, int64, string, func(), error) {
	switch {
	case len(parts) > 0:
		boundary := randomBoundary()
		counter := &byteCounter{}
		if err := writeForm(counter, boundary, parts, true); err != nil {
			return nil, 0, "", nil, err
		}
		reader, writer := io.Pipe()
		go func() {
			writer.CloseWithError(writeForm(writer, boundary, parts, false))
		}()
		return reader, counter.n, "multipart/form-data; boundary=" + boundary, func() { reader.Close() }, nil
	case file != "":
		opened, err := os.Open(file)
		if err != nil {
			return nil, 0, "", nil, err
		}
		info, err := opened.Stat()
		if err != nil {
			opened.Close()
			return nil, 0, "", nil, err
		}
		if info.IsDir() {
			opened.Close()
			return nil, 0, "", nil, fmt.Errorf("%s is a folder", file)
		}
		return opened, info.Size(), typeOfFile(file), func() { opened.Close() }, nil
	}
	return strings.NewReader(body), int64(len(body)), "", func() {}, nil
}

func randomBoundary() string {
	var b [24]byte
	if _, err := cryptorand.Read(b[:]); err != nil {
		panic(err)
	}
	return fmt.Sprintf("qoqi%x", b[:])
}

// saveBody writes the body of an answer to a file, by way of a file next
// to it renamed at the end: the file is never there half written.
func saveBody(body io.Reader, path string) error {
	partial, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".part*")
	if err != nil {
		return err
	}
	_, err = io.Copy(partial, body)
	if closed := partial.Close(); err == nil {
		err = closed
	}
	if err == nil {
		err = os.Rename(partial.Name(), path)
	}
	if err != nil {
		os.Remove(partial.Name())
	}
	return err
}

// newRequest builds the request of transfer and stream from their first
// six arguments: the method, the address, the headers, then the body, the
// file or the form sent. Without a request, kind and reason say why;
// done closes what the body is read from, once the request is sent.
func newRequest(args []Value) (request *http.Request, done func(), kind, reason string, err error) {
	method, err := argString(args, 0)
	if err != nil {
		return nil, nil, "", "", err
	}
	address, err := argString(args, 1)
	if err != nil {
		return nil, nil, "", "", err
	}
	headers, err := argStrings(args, 2)
	if err != nil {
		return nil, nil, "", "", err
	}
	body, err := argString(args, 3)
	if err != nil {
		return nil, nil, "", "", err
	}
	file, err := argString(args, 4)
	if err != nil {
		return nil, nil, "", "", err
	}
	flat, err := argStrings(args, 5)
	if err != nil {
		return nil, nil, "", "", err
	}
	parts, err := formParts(flat)
	if err != nil {
		return nil, nil, "", "", err
	}

	parsed, err := url.Parse(address)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return nil, nil, "bad url", "an address starts with http:// or https:// and names a host", nil
	}
	content, length, contentType, done, err := requestBody(body, file, parts)
	if err != nil {
		// A file of this machine that cannot be read: the path says which
		return nil, nil, "other", err.Error(), nil
	}
	request, err = http.NewRequest(method, address, content)
	if err != nil {
		done()
		return nil, nil, "bad url", err.Error(), nil
	}
	request.ContentLength = length
	if length == 0 {
		request.Body = http.NoBody
	}
	if contentType != "" {
		request.Header.Set("Content-Type", contentType)
	}
	for i := 0; i+1 < len(headers); i += 2 {
		// A form says its own type: its boundary is in it
		if len(parts) > 0 && strings.EqualFold(headers[i], "Content-Type") {
			continue
		}
		request.Header.Set(headers[i], headers[i+1])
	}
	return request, done, "", "", nil
}

// noAnswerOf names why a request got no answer, and says it without the
// method and the address, which std.http says itself.
func noAnswerOf(err error) (kind, reason string) {
	kind, reason = kindOfNetworkError(err), err.Error()
	var wrapped *url.Error
	if errors.As(err, &wrapped) {
		reason = wrapped.Err.Error()
	}
	return kind, reason
}

// httpStream is an answer whose body is read as it comes, a line at a
// time. Its timer cancels the exchange when nothing has come for as long
// as the timeout says.
type httpStream struct {
	ctx      context.Context
	cancel   context.CancelFunc
	timer    *time.Timer
	timeout  time.Duration
	timedOut atomic.Bool
	body     io.ReadCloser
	reader   *bufio.Reader
	afterCR  bool   // the last line ended with \r: a \n that follows is part of its end
	done     func() // closes what the request's body was read from
}

func newHTTPStream(timeout time.Duration, done func()) *httpStream {
	ctx, cancel := context.WithCancel(context.Background())
	stream := &httpStream{ctx: ctx, cancel: cancel, timeout: timeout, done: done}
	stream.timer = time.AfterFunc(timeout, func() {
		stream.timedOut.Store(true)
		cancel()
	})
	stream.timer.Stop()
	return stream
}

// line reads the next line, as SSE splits them: at \n, \r\n or \r. It
// reports the end of the body when nothing is left; a last line without
// an end is a line.
func (s *httpStream) line() (string, bool, error) {
	s.timer.Reset(s.timeout)
	defer s.timer.Stop()
	var line []byte
	for {
		c, err := s.reader.ReadByte()
		if err == io.EOF {
			if len(line) > 0 {
				return string(line), false, nil
			}
			return "", true, nil
		}
		if err != nil {
			return "", false, err
		}
		if s.afterCR {
			s.afterCR = false
			if c == '\n' {
				continue
			}
		}
		switch c {
		case '\n':
			return string(line), false, nil
		case '\r':
			s.afterCR = true
			return string(line), false, nil
		}
		if len(line) >= maxBody {
			return "", false, fmt.Errorf("a line of the answer weighs more than %d MB", maxBody>>20)
		}
		line = append(line, c)
	}
}

// failure names why the body could not be read.
func (s *httpStream) failure(err error) (kind, reason string) {
	if s.timedOut.Load() {
		return "timeout", fmt.Sprintf("nothing came for %d ms", s.timeout.Milliseconds())
	}
	return noAnswerOf(err)
}

func (s *httpStream) close() {
	s.timer.Stop()
	s.cancel()
	if s.body != nil {
		s.body.Close()
	}
	s.done()
}

func (vm *VM) httpStreamOf(args []Value) (*httpStream, int64, error) {
	id, err := argInt(args, 0)
	if err != nil {
		return nil, 0, err
	}
	stream, ok := vm.streams[id]
	if !ok {
		return nil, 0, fmt.Errorf("there is no stream %d: it was closed, or read to its end", id)
	}
	return stream, id, nil
}

func (vm *VM) closeStream(id int64) {
	if stream, ok := vm.streams[id]; ok {
		delete(vm.streams, id)
		stream.close()
	}
}
