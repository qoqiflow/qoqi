package flowd

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/qoqiflow/qoqi/internal/ast"
	"github.com/qoqiflow/qoqi/internal/core"
	"github.com/qoqiflow/qoqi/internal/flowrt"
	"github.com/qoqiflow/qoqi/internal/flows"
	"github.com/qoqiflow/qoqi/internal/ir"
	"github.com/qoqiflow/qoqi/internal/program"
	"github.com/qoqiflow/qoqi/internal/project"
)

// Deploying: a daemon runs without stopping, and a program comes to it,
// or a new version of one, as a package. The version is checked against
// the one served before, from the lock the store keeps: a change of a
// stage no migration answers is refused while an instance is there. A
// version accepted is the newest at once: what runs ends its turn on the
// version before, and each instance moves at its next stage.

// Package is a program as it is deployed: compiled where it is written,
// served by a daemon that may run elsewhere.
type Package struct {
	Name string `json:"name"`
	// Program is the program, as program.Encode writes it: its IR, which
	// the daemon compiles for the machine it runs
	Program    json.RawMessage    `json:"program"`
	Flows      []string           `json:"flows"`
	Migrations []flowrt.Migration `json:"migrations,omitempty"`
	Schema     *Schema            `json:"schema,omitempty"`

	// Sources are the files it was compiled from, for the pages
	Sources map[string]string `json:"sources,omitempty"`

	// Queues are the queues its project declares, as qoqi.json writes
	// them: "env:BILLING_URL" is read from the daemon's environment
	Queues map[string]project.QueueConfig `json:"queues,omitempty"`
}

// Report is what a deploy did, or would do.
type Report struct {
	Seq     int64  `json:"seq,omitempty"` // the deploy, in the history of the store
	Program string `json:"program"`
	Version string `json:"version"`
	Before  string `json:"before,omitempty"` // the version it replaces
	New     bool   `json:"new,omitempty"`    // a program the daemon did not serve
	Same    bool   `json:"same,omitempty"`   // the version served already

	// Changes are what this version changed of the stages of the one
	// before; Said, the steps versions still alive may send
	Changes []string `json:"changes,omitempty"`
	Said    []string `json:"said,omitempty"`

	// Moved is how many instances alive on another version moved to this
	// one while they waited, Passing which; Moving, how many did not, and
	// move at their next stage, Staying saying why. Dry, those that would
	Moved   int           `json:"moved"`
	Passing []string      `json:"passing,omitempty"`
	Moving  int           `json:"moving"`
	Staying []flowrt.Move `json:"staying,omitempty"`

	// Lock is what the version leaves, to be kept with its source
	Lock *flowrt.Lock `json:"lock"`
}

// Refused is a version a daemon will not serve, and why.
type Refused struct {
	Program string
	Why     []string
}

func (r *Refused) Error() string {
	return fmt.Sprintf("this version of %s is refused:\n  %s", r.Program, strings.Join(r.Why, "\n  "))
}

// Deploy checks a version of a program against what the daemon serves,
// and, unless dry, serves it: in place of the version before, or beside
// the programs served.
func (d *Daemon) Deploy(pkg *Package, dry bool) (*Report, error) {
	d.deploying.Lock()
	defer d.deploying.Unlock()
	return d.deployLocked(pkg, dry, false)
}

type deploymentPlan struct {
	report   *Report
	record   *flowrt.Deployed
	activate func()
}

func (d *Daemon) deployLocked(pkg *Package, dry, following bool) (*Report, error) {
	plan, err := d.plan(pkg, dry, following)
	if err != nil {
		return nil, err
	}
	if !dry {
		if err := d.publish([]*deploymentPlan{plan}); err != nil {
			return nil, err
		}
	}
	return plan.report, nil
}

// No fallible validation or publication writes after the commit.
func (d *Daemon) publish(plans []*deploymentPlan) error {
	var records []flowrt.Deployed
	var reports []*Report
	for _, p := range plans {
		if p.record != nil {
			records = append(records, *p.record)
			reports = append(reports, p.report)
		}
	}
	switch len(records) {
	case 0:
	case 1:
		seq, err := d.Deployments.PutDeployment(records[0])
		if err != nil {
			return err
		}
		reports[0].Seq = seq
	default:
		batch, ok := d.Deployments.(interface {
			PutDeployments([]flowrt.Deployed) ([]int64, error)
		})
		if !ok {
			return errors.New("deployment store does not support atomic batches")
		}
		seqs, err := batch.PutDeployments(records)
		if err != nil {
			return err
		}
		for i, seq := range seqs {
			reports[i].Seq = seq
		}
	}
	for _, p := range plans {
		p.activate()
	}
	return nil
}

func inventory(store flowrt.Store) ([]*flowrt.Instance, error) {
	if strict, ok := store.(interface {
		Inventory(string, flowrt.Status) ([]*flowrt.Instance, error)
	}); ok {
		return strict.Inventory("", "")
	}
	rows := store.List("", "")
	if rows == nil {
		return nil, errors.New("cannot confirm the instance inventory")
	}
	return rows, nil
}

func (d *Daemon) plan(pkg *Package, dry, following bool) (*deploymentPlan, error) {
	chunk, err := program.Decode(pkg.Program)
	if err != nil {
		return nil, &Refused{Program: pkg.Name, Why: []string{"the program cannot be read: " + err.Error()}}
	}
	// Compiled here, for the machine this daemon runs: a program it cannot
	// run is refused now, rather than at its first instance
	if err := flowrt.Prepare(chunk); err != nil {
		return nil, &Refused{Program: pkg.Name, Why: []string{"the program cannot be compiled here: " + err.Error()}}
	}
	if pkg.Name == "" || len(pkg.Flows) == 0 {
		return nil, &Refused{Program: pkg.Name, Why: []string{"a program deployed has a name and a flow"}}
	}
	if err := oneOfEachName(pkg.Name, pkg.Flows); err != nil {
		return nil, &Refused{Program: pkg.Name, Why: []string{err.Error()}}
	}
	other, err := d.sharingTables(pkg.Name, !d.restoring)
	if err != nil {
		return nil, err
	}
	if other != "" {
		return nil, &Refused{Program: pkg.Name, Why: []string{fmt.Sprintf("%s would keep its instances in the tables of %s, deployed here already: their names differ by case or by a sign only. Deploy it under another name", pkg.Name, other)}}
	}
	version := chunk.Fingerprint()
	report := &Report{Program: pkg.Name, Version: version}

	programs, _, _ := d.snapshot()
	var served *Program
	for i := range programs {
		if programs[i].Name == pkg.Name {
			served = &programs[i]
		}
	}
	// A flow belongs to one program, and is started by its name
	for _, p := range programs {
		if p.Name == pkg.Name {
			continue
		}
		for _, flow := range p.Flows {
			for _, mine := range pkg.Flows {
				if flows.FlowName(flow) == flows.FlowName(mine) {
					return nil, &Refused{Program: pkg.Name, Why: []string{fmt.Sprintf("%s has a flow %s already: a flow belongs to one program", p.Name, flows.FlowName(flow))}}
				}
			}
		}
	}

	var store flowrt.Store
	if served != nil {
		store = served.Runtime.Store
		report.Before = served.Runtime.Newest().Fingerprint()
		report.Same = report.Before == version
	} else {
		if held := d.heldOf(pkg.Name); held != nil {
			// Its instances, set aside, are taken up by this version
			store = held.Store
		} else if d.Open == nil {
			return nil, &Refused{Program: pkg.Name, Why: []string{"this daemon serves the programs it was made with, and no other"}}
		} else if store, err = d.Open(pkg.Name); err != nil {
			return nil, err
		}
		report.New = true
	}

	// The version before, as the store keeps its lock
	previous, err := d.readDeployment(pkg.Name)
	if err != nil {
		return nil, err
	}
	var last *flowrt.Lock
	if previous != nil && len(previous.Lock) != 0 {
		if err := json.Unmarshal(previous.Lock, &last); err != nil {
			return nil, fmt.Errorf("reading the previous lock for %s: %w", pkg.Name, err)
		}
	}
	rows, err := inventory(store)
	if err != nil {
		return nil, fmt.Errorf("reading instances of %s: %w", pkg.Name, err)
	}
	alive := func(match func(*flowrt.Instance) bool) int {
		n := 0
		for _, inst := range rows {
			if inst.Status != flowrt.Done && inst.Status != flowrt.Failed && match(inst) {
				n++
			}
		}
		return n
	}
	shapes := flowrt.ShapesOf(chunk, pkg.Flows)
	if last != nil {
		changes := flowrt.Changes(last.Flows, shapes)
		for _, change := range changes {
			report.Changes = append(report.Changes, change.String())
		}
		// A change no migration answers leaves the instances there behind:
		// refused while any is alive
		var blocking []string
		for _, left := range flowrt.Unanswered(changes, last.Flows, shapes, pkg.Migrations) {
			n := alive(func(inst *flowrt.Instance) bool { return inst.Flow == left.Flow })
			if n > 0 {
				blocking = append(blocking, fmt.Sprintf("%s (%d instances of %s alive)", left, n, left.Flow))
			}
		}
		if len(blocking) > 0 {
			blocking = append(blocking, "write a migrate fn for each, or let the instances end first")
			return nil, &Refused{Program: pkg.Name, Why: blocking}
		}
	}
	steps := flowrt.StepsOf(chunk)
	before, said := flowrt.StillSent(last, version, steps, func(v string) int {
		return alive(func(inst *flowrt.Instance) bool { return inst.Version == v })
	})
	report.Said = said
	report.Lock = &flowrt.Lock{Format: flowrt.LockFormat, Version: version, Flows: shapes, Steps: steps, Before: before}
	report.Moving = alive(func(inst *flowrt.Instance) bool { return inst.Version != "" && inst.Version != version })

	queues, err := queuesOf(pkg)
	if queues != nil {
		queues.Log = func(format string, args ...any) { fmt.Fprintf(d.Log, "qoqi: "+pkg.Name+": "+format+"\n", args...) }
	}
	if err != nil {
		return nil, &Refused{Program: pkg.Name, Why: []string{err.Error()}}
	}
	plan := &deploymentPlan{report: report}
	data, err := json.Marshal(pkg)
	if err != nil {
		return nil, err
	}
	samePackage := previous != nil && previous.Version == version && bytes.Equal(previous.Package, data)
	if previous != nil && !samePackage {
		report.Same = false
	}
	if !report.Same && (dry || report.Moving > 0) {
		report.moves(flowrt.WouldMoveNamed(pkg.Name, chunk, store, d.shapesOf(pkg.Name)))
	}
	if dry {
		return plan, nil
	}
	if d.Deployments != nil {
		switch {
		case samePackage:
			report.Seq = previous.Seq
		case following || d.restoring:
			// Old releases may omit fields which are now encoded explicitly.
			if previous == nil || previous.Version != version {
				return nil, fmt.Errorf("%s changed during activation, retrying", pkg.Name)
			}
			var saved Package
			if err := json.Unmarshal(previous.Package, &saved); err != nil {
				return nil, err
			}
			canonical, err := json.Marshal(saved)
			if err != nil || !bytes.Equal(canonical, data) {
				return nil, fmt.Errorf("%s package changed during activation, retrying", pkg.Name)
			}
			report.Seq = previous.Seq
		default:
			lock, err := json.Marshal(report.Lock)
			if err != nil {
				return nil, err
			}
			summary, err := json.Marshal(report)
			if err != nil {
				return nil, err
			}
			plan.record = &flowrt.Deployed{Name: pkg.Name, Version: version, At: time.Now().UnixMilli(), Package: data, Lock: lock, Report: summary}
		}
	}
	plan.activate = func() {
		var boundary flowrt.Boundary
		var sends core.Queues
		if queues != nil {
			sends = queues
			// What crosses to the application is in the form of the boundary
			boundary = Boundary{Schema: pkg.Schema}
		}
		if served != nil {
			served.Runtime.Deploy(chunk, sends, boundary)
		} else {
			rt := flowrt.New(chunk, store, d.Out)
			rt.Name = pkg.Name
			rt.Workers = d.Workers
			rt.Shapes = d.shapesOf(pkg.Name)
			rt.Queues, rt.Boundary = sends, boundary
			d.observe(rt)
			rt.Finished = d.poke
			name := pkg.Name
			rt.Problem = func(id string, err error) {
				// One instance the store cannot run is put aside; the others run
				fmt.Fprintf(d.Log, "qoqi: %s: instance %s: %v\n", name, id, err)
			}
			served = &Program{Name: pkg.Name, Runtime: rt}
		}

		// The instances that wait on another version move to this one now,
		// when it does what they did since their stage
		report.moves(served.Runtime.MoveAll(false))

		d.pmu.Lock()
		served.seq = report.Seq
		served.Flows = append([]string(nil), pkg.Flows...)
		kept := false
		for i := range d.Programs {
			if d.Programs[i].Name == pkg.Name {
				d.Programs[i] = *served
				kept = true
			}
		}
		if !kept {
			d.Programs = append(d.Programs, *served)
		}
		delete(d.held, pkg.Name)
		if d.schemas == nil {
			d.schemas, d.sources = map[string]*Schema{}, map[string]map[string]string{}
		}
		if pkg.Schema != nil {
			schema := *pkg.Schema
			schema.Files = nil
			for file := range pkg.Sources {
				schema.Files = append(schema.Files, file)
			}
			sort.Strings(schema.Files)
			d.schemas[pkg.Name] = &schema
		} else {
			delete(d.schemas, pkg.Name)
		}
		d.sources[pkg.Name] = pkg.Sources
		d.Flows = nil
		var schemas []*Schema
		for _, p := range d.Programs {
			d.Flows = append(d.Flows, p.Flows...)
			if s := d.schemas[p.Name]; s != nil {
				schemas = append(schemas, s)
			}
		}
		d.Schema = nil
		if len(schemas) > 0 {
			d.Schema = MergeSchemas("", schemas)
		}
		d.pmu.Unlock()

		// The pages ask again what the program is, and its versions
		d.hub.send(Event{Kind: "deploy", At: stamp(), Text: pkg.Name})
		switch {
		case report.New && report.Moved+report.Moving > 0:
			// Held before: its instances set aside move to it, or stay aside
			fmt.Fprintf(d.Log, "qoqi: %s deployed, version %s: %s; %d instances moved to it, %d did not\n", pkg.Name, shortVersion(version), strings.Join(pkg.Flows, ", "), report.Moved, report.Moving)
			for _, m := range report.Staying {
				fmt.Fprintf(d.Log, "qoqi: %s: %s stays on version %s: %s\n", pkg.Name, m.ID, shortVersion(m.From), m.Why)
			}
		case report.New:
			fmt.Fprintf(d.Log, "qoqi: %s deployed, version %s: %s\n", pkg.Name, shortVersion(version), strings.Join(pkg.Flows, ", "))
		case report.Same:
			fmt.Fprintf(d.Log, "qoqi: %s is version %s already\n", pkg.Name, shortVersion(version))
		default:
			fmt.Fprintf(d.Log, "qoqi: %s deployed, version %s; %d instances moved to it, %d move at their next stage\n", pkg.Name, shortVersion(version), report.Moved, report.Moving)
		}
		d.poke()
	}
	return plan, nil
}

// maxStaying is how many instances that move a report names, and how many
// that stay it says why of.
const maxStaying = 500

// moves counts what became of the instances on another version.
func (r *Report) moves(moves []flowrt.Move) {
	r.Moved, r.Passing, r.Moving, r.Staying = 0, nil, 0, nil
	for _, m := range moves {
		if m.Moved {
			r.Moved++
			if len(r.Passing) < maxStaying {
				r.Passing = append(r.Passing, m.ID)
			}
			continue
		}
		r.Moving++
		// Why, for the first: the report is kept with the deploy
		if len(r.Staying) < maxStaying {
			r.Staying = append(r.Staying, m)
		}
	}
}

// lastDeployed is the last deploy of a program the store keeps, or nil.
func (d *Daemon) lastDeployed(name string) *flowrt.Deployed {
	dep, _ := d.readDeployment(name)
	return dep
}

func (d *Daemon) readDeployment(name string) (*flowrt.Deployed, error) {
	if d.Deployments == nil {
		return nil, nil
	}
	deployed, err := d.Deployments.Deployments()
	if err != nil {
		return nil, fmt.Errorf("reading deployments: %w", err)
	}
	for _, dep := range deployed {
		if dep.Name == name {
			return &dep, nil
		}
	}
	return nil, nil
}

// lastLock is the lock the last deploy of a program left, or nil.
func (d *Daemon) lastLock(name string) *flowrt.Lock {
	if dep := d.lastDeployed(name); dep != nil {
		var lock flowrt.Lock
		if json.Unmarshal(dep.Lock, &lock) == nil {
			return &lock
		}
	}
	return nil
}

// shapesOf gives the stages of each version of a program, as the lock of
// its deploy keeps them: for the instances on a version whose bytecode
// this qoqi cannot read.
func (d *Daemon) shapesOf(name string) func(version string) (flowrt.Shapes, bool) {
	return func(version string) (flowrt.Shapes, bool) {
		if d.Deployments == nil {
			return nil, false
		}
		history, err := d.Deployments.History(name, false)
		if err != nil {
			return nil, false
		}
		for i := len(history) - 1; i >= 0; i-- {
			if history[i].Version != version {
				continue
			}
			var lock flowrt.Lock
			if json.Unmarshal(history[i].Lock, &lock) == nil && lock.Flows != nil {
				return lock.Flows, true
			}
		}
		return nil, false
	}
}

// Restore serves again what was deployed to the store, when the daemon
// starts: a daemon started with no program serves what it served. A
// program it cannot serve is said, with what to do, and the others are
// served. One whose bytecode is of a format this qoqi does not read is
// held: its instances are set aside, neither run nor failed, until it is
// deployed again.
func (d *Daemon) Restore() error {
	if d.Deployments == nil {
		return nil
	}
	deployed, err := d.Deployments.Deployments()
	if err != nil {
		return err
	}
	// Against what is served alone: two programs whose tables are the
	// same, deployed before it was refused, are served one only
	d.restoring = true
	defer func() { d.restoring = false }()
	for _, dep := range deployed {
		var pkg Package
		if err := json.Unmarshal(dep.Package, &pkg); err != nil {
			fmt.Fprintf(d.Log, "qoqi: %s is not served: what was deployed of it cannot be read: %v\n  deploy it again: qoqi deploy\n", dep.Name, err)
			continue
		}
		if other, _ := d.sharingTables(pkg.Name, false); other != "" {
			fmt.Fprintf(d.Log, "qoqi: %s is not served: its tables are those of %s, served already; deploy it under another name\n", pkg.Name, other)
			continue
		}
		if _, err := program.Decode(pkg.Program); err != nil {
			if err := d.hold(&pkg, dep.Version, err); err != nil {
				return err
			}
			continue
		}
		if _, err := d.Deploy(&pkg, false); err != nil {
			if errors.Is(err, flowrt.ErrNameOwned) {
				return err
			}
			fmt.Fprintf(d.Log, "qoqi: %s is not served: %v\n  deploy it again: qoqi deploy\n", pkg.Name, err)
		}
	}
	return nil
}

// Held is a program deployed to the store that the daemon does not serve:
// its IR is of a format this qoqi does not read. Its instances are
// set aside, neither run nor failed, and nothing of theirs is lost; a
// deploy of it takes them up, each that its new version does as it did.
type Held struct {
	Name    string
	Version string // the version deployed last, which this qoqi does not read
	Flows   []string
	Store   flowrt.Store
	Why     string // why it is not served, and what to do
}

// hold keeps a program whose IR this qoqi cannot read, unserved, and says
// so.
func (d *Daemon) hold(pkg *Package, version string, unread error) error {
	why := fmt.Sprintf("%s was deployed as a program this qoqi cannot read (%v): deploy it again (qoqi deploy)", pkg.Name, unread)
	format := program.FormatOf(pkg.Program)
	if len(pkg.Program) == 0 {
		format = "bytecode" // deployed by a qoqi of before the IR
	}
	if format != "" && format != ir.Format {
		why = fmt.Sprintf("%s was deployed as %s, which this qoqi does not read: deploy it again (qoqi deploy)", pkg.Name, format)
	}
	if d.Open == nil {
		fmt.Fprintf(d.Log, "qoqi: %s\n", why)
		return nil
	}
	store, err := d.Open(pkg.Name)
	if err != nil {
		return fmt.Errorf("opening held program %s: %w", pkg.Name, err)
	}
	alive := 0
	rows, err := inventory(store)
	if err != nil {
		return fmt.Errorf("reading held program %s: %w", pkg.Name, err)
	}
	for _, inst := range rows {
		if inst.Status != flowrt.Done && inst.Status != flowrt.Failed {
			alive++
		}
	}
	fmt.Fprintf(d.Log, "qoqi: %s; its %d instances alive wait until then, and nothing of theirs is lost\n", why, alive)
	d.pmu.Lock()
	if d.held == nil {
		d.held = map[string]*Held{}
	}
	d.held[pkg.Name] = &Held{Name: pkg.Name, Version: version, Flows: pkg.Flows, Store: store, Why: why}
	d.pmu.Unlock()
	return nil
}

// heldOf is the program held of that name, or nil.
func (d *Daemon) heldOf(name string) *Held {
	d.pmu.RLock()
	defer d.pmu.RUnlock()
	return d.held[name]
}

// Held are the programs held, by name.
func (d *Daemon) Held() []*Held { return d.helds() }

// helds are the programs held, by name.
func (d *Daemon) helds() []*Held {
	d.pmu.RLock()
	defer d.pmu.RUnlock()
	var out []*Held
	for _, h := range d.held {
		out = append(out, h)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// queuesOf are where the queues of a package are served, read from the
// daemon's environment where the package says "env:NAME".
func queuesOf(pkg *Package) (*flowrt.HTTPQueues, error) {
	if len(pkg.Queues) == 0 {
		return nil, nil
	}
	cfg := &project.Config{Queues: pkg.Queues, Path: "the qoqi.json of " + pkg.Name}
	queues := map[string]flowrt.Queue{}
	for _, name := range cfg.QueueNames() {
		url, secret, err := cfg.Queue(name)
		if err != nil {
			return nil, err
		}
		queues[name] = flowrt.Queue{URL: url, Secret: secret, Concurrency: pkg.Queues[name].Concurrency}
	}
	return flowrt.NewHTTPQueues(queues), nil
}

// DeployAll deploys programs together: each checked first, the flows of
// one against the others' too, then all served; none is served when one
// is refused.
func (d *Daemon) DeployAll(pkgs []*Package, dry bool) ([]*Report, error) {
	d.deploying.Lock()
	defer d.deploying.Unlock()
	owner := map[string]string{}
	tables := map[string]string{}
	for _, pkg := range pkgs {
		if pkg == nil {
			return nil, errors.New("empty package")
		}
		prefix := flowrt.TablesOf(pkg.Name)
		if other, ok := tables[prefix]; ok {
			return nil, &Refused{Program: pkg.Name, Why: []string{fmt.Sprintf("%s and %s would use the same tables", other, pkg.Name)}}
		}
		tables[prefix] = pkg.Name
		for _, flow := range pkg.Flows {
			name := flows.FlowName(flow)
			if other, taken := owner[name]; taken {
				return nil, &Refused{Program: pkg.Name, Why: []string{fmt.Sprintf("%s and %s both have a flow %s: a flow belongs to one program", other, pkg.Name, name)}}
			}
			owner[name] = pkg.Name
		}
	}
	var reports []*Report
	var plans []*deploymentPlan
	for _, pkg := range pkgs {
		plan, err := d.plan(pkg, dry, false)
		if err != nil {
			return nil, err
		}
		plans = append(plans, plan)
		reports = append(reports, plan.report)
	}
	if !dry {
		if err := d.publish(plans); err != nil {
			return nil, err
		}
	}
	return reports, nil
}

// deploy is POST /api/deploy: DeployAll.
func (d *Daemon) deploy(w http.ResponseWriter, r *http.Request) {
	var asked struct {
		Programs []*Package `json:"programs"`
		Dry      bool       `json:"dry"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<20)).Decode(&asked); err != nil || len(asked.Programs) == 0 {
		fail(w, http.StatusBadRequest, "request", "the request is JSON: {\"programs\": [...], \"dry\": false}, as qoqi deploy writes it")
		return
	}
	var names []string
	for _, pkg := range asked.Programs {
		if pkg != nil {
			names = append(names, pkg.Name)
		}
	}
	r.SetPathValue("program", strings.Join(names, ","))
	r.SetPathValue("dry", fmt.Sprint(asked.Dry))
	reports, err := d.DeployAll(asked.Programs, asked.Dry)
	if err != nil {
		refused(w, err)
		return
	}
	answer(w, http.StatusOK, map[string]any{"reports": reports, "dry": asked.Dry})
}

func refused(w http.ResponseWriter, err error) {
	if r, ok := err.(*Refused); ok {
		fail(w, http.StatusConflict, "refused", r.Error())
		return
	}
	fail(w, http.StatusInternalServerError, "deploy", err.Error())
}

// shortVersion is a version as people read it: its first letters.
func shortVersion(version string) string {
	version = strings.TrimPrefix(version, "sha256:")
	if len(version) > 8 {
		return version[:8]
	}
	return version
}

// PackageOf is what is deployed of a program compiled: its flows, its
// IR, its migrations, what the pages know of it, and its files.
func PackageOf(name, file string, prog *ast.Program, compiled *program.Program, sources map[string]string) (*Package, error) {
	code, err := compiled.Encode()
	if err != nil {
		return nil, err
	}
	var files []string
	for f := range sources {
		files = append(files, f)
	}
	sort.Strings(files)
	served := flows.FlowsOf(prog)
	if err := oneOfEachName(name, served); err != nil {
		return nil, err
	}
	return &Package{
		Name:       name,
		Program:    code,
		Flows:      served,
		Migrations: flows.MigrationsOf(prog),
		Schema:     SchemaOf(file, prog, files),
		Sources:    sources,
	}, nil
}

// Undeploy takes a program away: the daemon serves it no more, nor does
// one started on the store. Refused while an instance of it is alive, or
// while one runs: they are ended first, by cancel or end. What its
// instances were is kept in the store, and its versions in the history.
func (d *Daemon) Undeploy(name string) error {
	d.deploying.Lock()
	defer d.deploying.Unlock()
	var served *Program
	for _, p := range d.programs() {
		if p.Name == name {
			p := p
			served = &p
		}
	}
	if served == nil {
		return &Refused{Program: name, Why: []string{"this daemon serves no program " + name}}
	}
	var alive []string
	rows, err := inventory(served.Runtime.Store)
	if err != nil {
		return err
	}
	for _, inst := range rows {
		if inst.Status != flowrt.Done && inst.Status != flowrt.Failed {
			alive = append(alive, inst.ID)
		}
	}
	if len(alive) > 0 || served.Runtime.Busy() > 0 {
		sort.Strings(alive)
		if len(alive) > 5 {
			alive = append(alive[:5], fmt.Sprintf("and %d more", len(alive)-5))
		}
		return &Refused{Program: name, Why: []string{
			fmt.Sprintf("%d instances of it are alive: %s", len(alive), strings.Join(alive, ", ")),
			"end each first, qoqi cancel or qoqi end, then take it away",
		}}
	}
	if d.Deployments != nil {
		report, _ := json.Marshal(map[string]any{"removed": true})
		if _, err := d.Deployments.PutDeployment(flowrt.Deployed{Name: name, At: time.Now().UnixMilli(), Package: []byte("{}"), Lock: []byte("{}"), Report: report}); err != nil {
			return err
		}
	}
	d.forget(name)
	return nil
}

// forget serves a program no more.
func (d *Daemon) forget(name string) {
	d.pmu.Lock()
	kept := d.Programs[:0]
	d.Flows = nil
	for _, p := range d.Programs {
		if p.Name != name {
			kept = append(kept, p)
			d.Flows = append(d.Flows, p.Flows...)
		}
	}
	d.Programs = kept
	delete(d.schemas, name)
	delete(d.sources, name)
	var schemas []*Schema
	for _, p := range d.Programs {
		if s := d.schemas[p.Name]; s != nil {
			schemas = append(schemas, s)
		}
	}
	d.Schema = nil
	if len(schemas) > 0 {
		d.Schema = MergeSchemas("", schemas)
	}
	d.pmu.Unlock()
	d.hub.send(Event{Kind: "deploy", At: stamp(), Text: name})
	fmt.Fprintf(d.Log, "qoqi: %s taken away\n", name)
}

// Follow serves what another daemon sharing the store deployed since it
// last looked: a new version of a program, a program new, one taken
// away. Each daemon deploys to the store, and the others follow.
func (d *Daemon) Follow() error {
	if d.Deployments == nil || d.Open == nil {
		return nil
	}
	d.mu.Lock()
	seen := d.followed
	d.mu.Unlock()
	if newest, err := d.Deployments.LastDeploy(); err != nil || newest <= seen {
		return err
	}
	d.deploying.Lock()
	defer d.deploying.Unlock()
	history, err := d.Deployments.History("", false)
	if err != nil || len(history) == 0 {
		return err
	}
	if history[len(history)-1].Seq <= seen {
		return nil
	}
	last := map[string]flowrt.Deployed{}
	var names []string
	for _, dep := range history {
		if _, ok := last[dep.Name]; !ok {
			names = append(names, dep.Name)
		}
		last[dep.Name] = dep
	}
	served := map[string]int64{}
	for _, p := range d.programs() {
		served[p.Name] = p.seq
	}
	for _, name := range names {
		dep := last[name]
		seq, serving := served[name]
		switch {
		case dep.Version == "" && serving:
			d.forget(name)
		case dep.Version != "" && dep.Seq != seq:
			if held := d.heldOf(name); held != nil && held.Version == dep.Version {
				// Held already, for a bytecode this qoqi does not read
				continue
			}
			full, ok := d.Deployments.Deploy(dep.Seq)
			if !ok {
				return fmt.Errorf("reading deploy %d of %s failed, retrying", dep.Seq, name)
			}
			var pkg Package
			if err := json.Unmarshal(full.Package, &pkg); err != nil {
				return fmt.Errorf("what was deployed of %s cannot be read: %v", name, err)
			}
			if _, err := d.deployLocked(&pkg, false, true); err != nil {
				return fmt.Errorf("%s, deployed by another daemon, is not served here: %w", name, err)
			}
		}
	}
	d.mu.Lock()
	d.followed = history[len(history)-1].Seq
	d.mu.Unlock()
	return nil
}

// undeploy is POST /api/undeploy: {"program": "shop"}.
func (d *Daemon) undeploy(w http.ResponseWriter, r *http.Request) {
	var asked struct {
		Program string `json:"program"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&asked); err != nil || asked.Program == "" {
		fail(w, http.StatusBadRequest, "request", "the request is JSON: {\"program\": \"shop\"}")
		return
	}
	r.SetPathValue("program", asked.Program)
	if err := d.Undeploy(asked.Program); err != nil {
		refused(w, err)
		return
	}
	answer(w, http.StatusOK, map[string]string{"removed": asked.Program})
}

// sharingTables is another program, served or deployed here before,
// whose tables a program of that name would have: Shop for shop, a-b for
// a_b. Its instances would be run twice, by both.
func (d *Daemon) sharingTables(name string, deployedBefore bool) (string, error) {
	tables := flowrt.TablesOf(name)
	var names []string
	for _, p := range d.programs() {
		names = append(names, p.Name)
	}
	if deployedBefore && d.Deployments != nil {
		if history, err := d.Deployments.History("", false); err != nil {
			return "", err
		} else {
			for _, deployed := range history {
				names = append(names, deployed.Name)
			}
		}
	}
	for _, other := range names {
		if other != name && flowrt.TablesOf(other) == tables {
			return other, nil
		}
	}
	return "", nil
}
