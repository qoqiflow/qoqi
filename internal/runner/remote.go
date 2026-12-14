package runner

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/qoqiflow/qoqi/internal/flowd"
)

type remoteEngine struct {
	base, token string
	client      *http.Client
}

func connect(address, token string) (*remoteEngine, error) {
	if address == "" {
		address = os.Getenv("QOQI_URL")
	}
	if token == "" {
		token = os.Getenv("QOQI_TOKEN")
	}
	if address == "" {
		a, err := flowd.ReadAddress(flowd.Home())
		if err != nil {
			return nil, err
		}
		address = a.URL
		if token == "" {
			token = a.Token
		}
	}
	u, err := url.Parse(address)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Scheme != "http" && u.Scheme != "https") {
		return nil, errors.New("expected an HTTP or HTTPS daemon URL")
	}
	if token == "" {
		return nil, errors.New("flow.connect needs a daemon token or QOQI_TOKEN")
	}
	r := &remoteEngine{base: strings.TrimRight(address, "/") + "/api", token: token, client: &http.Client{
		Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
	if err := r.request("/flows", nil, nil); err != nil {
		return nil, err
	}
	return r, nil
}

func (r *remoteEngine) request(path string, body, reply any) error {
	method := http.MethodGet
	var buf bytes.Buffer
	if body != nil {
		method = http.MethodPost
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			return err
		}
		if buf.Len() > 1<<20 {
			return errors.New("flow request exceeds 1 MiB")
		}
	}
	req, err := http.NewRequest(method, r.base+path, &buf)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+r.token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := r.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	dec := json.NewDecoder(io.LimitReader(resp.Body, 32<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var failure struct{ Message string }
		if dec.Decode(&failure) == nil && failure.Message != "" {
			return errors.New(failure.Message)
		}
		return fmt.Errorf("flow daemon: %s", resp.Status)
	}
	if reply == nil {
		_, err := io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
		return err
	}
	return dec.Decode(reply)
}

func instancePath(id string) string { return "/instances/" + url.PathEscape(id) }

func (r *remoteEngine) Start(id, flow string, fields []byte) error {
	// The daemon builds inboxes itself. Remove only top-level inboxes,
	// preserving the type markers of nested structs and variants.
	var values map[string]json.RawMessage
	if err := json.Unmarshal(fields, &values); err != nil {
		return err
	}
	for name, raw := range values {
		var v struct {
			Type string `json:"$type"`
		}
		if json.Unmarshal(raw, &v) == nil && v.Type == "std.flow.Inbox" {
			delete(values, name)
		}
	}
	return r.request("/instances", map[string]any{"id": id, "flow": flow, "fields": values}, nil)
}

func (r *remoteEngine) View(id string) (flowd.View, error) {
	var view flowd.View
	err := r.request(instancePath(id), nil, &view)
	return view, err
}

func (r *remoteEngine) Send(id, inbox, key string, message []byte) (bool, error) {
	var reply struct{ Sent string }
	err := r.request(instancePath(id)+"/inboxes/"+url.PathEscape(inbox), map[string]any{"message": json.RawMessage(message), "key": key}, &reply)
	return reply.Sent == "delivered", err
}

func (r *remoteEngine) Cancel(id, reason string) error {
	return r.request(instancePath(id)+"/cancel", map[string]string{"reason": reason}, nil)
}

func (r *remoteEngine) Close() error { return nil }
