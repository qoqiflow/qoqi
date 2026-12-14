package flowd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/qoqiflow/qoqi/internal/flowrt"
	"github.com/qoqiflow/qoqi/internal/sqldb"
)

// Embedded runs just the calling application. It neither listens on a
// socket nor loads unrelated executable packages from the database.
type Embedded struct {
	daemon  *Daemon
	rt      *flowrt.Runtime
	store   *flowrt.SQL
	stop    context.CancelFunc
	done    chan struct{}
	failure error // published by closing done
}

func OpenEmbedded(pkg *Package, address string, workers int, upgrade bool) (*Embedded, error) {
	if pkg == nil || len(pkg.Flows) == 0 {
		return nil, errors.New("flow.open needs a program declaring a flow")
	}
	if workers < 1 || workers > 1024 {
		return nil, errors.New("workers must be between 1 and 1024")
	}
	if address == "" {
		address = strings.TrimSpace(os.Getenv("QOQI_STORE"))
	}
	if address == "" {
		address = "flows.db"
	}
	unlock, err := lockBootstrap(address)
	if err != nil {
		return nil, err
	}
	defer unlock()
	store, err := flowrt.OpenStore(address)
	if err != nil {
		// Neither a URL parse error nor a driver diagnostic should print credentials.
		if sqldb.IsServer(address) {
			return nil, unavailable(sqldb.KindOf(address))
		}
		return nil, err
	}
	ready := false
	defer func() {
		if !ready {
			store.Close()
		}
	}()
	store.ShareAs("embedded-" + NewToken()[:24])
	d, err := NewOf(nil)
	if err != nil {
		return nil, err
	}
	d.Log = os.Stderr
	d.Workers = workers
	d.Out = os.Stdout
	if os.Getenv("QOQI_LOG_OUTPUT") == "0" {
		d.Out = io.Discard
	}
	d.Open = func(name string) (flowrt.Store, error) { return store.DaemonProgram(name) }
	d.Deployments = store
	// Use the same migration checks, durable package history and leases as
	// qoqi serve. Never silently roll back a newer deployment on restart.
	plan, err := d.plan(pkg, false, false)
	if err != nil {
		return nil, err
	}
	if !upgrade && plan.record != nil {
		previous, err := d.readDeployment(pkg.Name)
		if err != nil {
			return nil, err
		}
		if previous != nil && previous.Version != plan.report.Version {
			return nil, fmt.Errorf("%s has a different deployed version; stop older workers and open with upgrade enabled", pkg.Name)
		}
	}
	if err := d.publish([]*deploymentPlan{plan}); err != nil {
		return nil, err
	}
	// Disable automatic discovery of other deployments in Daemon.Follow.
	d.Open = nil
	ctx, stop := context.WithCancel(context.Background())
	e := &Embedded{daemon: d, rt: d.programs()[0].Runtime, store: store, stop: stop, done: make(chan struct{})}
	ready = true
	go func() {
		e.failure = d.Run(ctx, 50*time.Millisecond)
		close(e.done)
	}()
	return e, nil
}

func (e *Embedded) Done() <-chan struct{} { return e.done }
func (e *Embedded) Err() error {
	select {
	case <-e.done:
		return e.failure
	default:
		return nil
	}
}

// Close is called after new operations have been stopped. Drain active
// turns before closing their store, leaving waiting instances intact.
func (e *Embedded) Close() error {
	e.stop()
	<-e.done
	for e.rt.Busy() > 0 {
		time.Sleep(10 * time.Millisecond)
	}
	return errors.Join(e.failure, e.store.Close())
}

// Start receives the typed fields of a Flow<T> from this same program.
// The runtime fills inbox names and capacities from its own manifest.
func (e *Embedded) Start(id, flow string, fields []byte) error {
	if !e.daemon.knows(flow) {
		return fmt.Errorf("no flow %s in this application", flow)
	}
	_, _, err := e.daemon.admit(e.rt, id, flow, fields)
	if err == nil {
		e.daemon.poke()
	}
	return err
}

func (e *Embedded) View(id string) (View, error) {
	inst, ok, err := e.rt.Store.Get(id)
	if err != nil {
		return View{}, err
	}
	if !ok {
		return View{}, fmt.Errorf("there is no instance %s", id)
	}
	return viewOf(inst), nil
}

func (e *Embedded) Send(id, inbox, key string, message []byte) (bool, error) {
	v, err := e.View(id)
	if err != nil {
		return false, err
	}
	schema, err := e.daemon.schemaAt(e.rt, v.Version)
	if err != nil {
		return false, err
	}
	if schema != nil {
		message, err = schema.ConformMessage(v.Flow, inbox, message)
		if err != nil {
			return false, err
		}
	}
	already, err := e.rt.Send(id, inbox, key, message)
	if err == nil && !already {
		e.daemon.poke()
	}
	return !already, err
}

func (e *Embedded) Cancel(id, reason string) error {
	if _, err := e.View(id); err != nil {
		return err
	}
	if why := e.rt.Aside(id); why != "" {
		return errors.New(why)
	}
	if err := e.rt.Cancel(id, reason); err != nil {
		return err
	}
	e.daemon.poke()
	return nil
}
