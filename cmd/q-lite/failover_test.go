package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"qlite/internal/engine"
)

// failoverState has the chosen node and count others, and replaces everything that
// would need a running core. Nodes in up pass a test.
type fixture struct {
	State
	up       map[string]bool
	core     bool
	later    []bool // what the checks of the node in use find before core counts
	bad      string // a node that keeps the test core from starting
	dns      bool
	calls    []string
	batches  [][]string
	replaced error
	during   func()
}

func failoverState(t *testing.T, count int) *fixture {
	t.Helper()
	s := testState(t)
	chosen := s.Groups[0].Nodes[0]
	chosen.Name = "n0"
	s.Profile.Node, s.Groups[0].Nodes = chosen, []engine.Node{chosen}
	for i := 1; i <= count; i++ {
		n := chosen
		n.ID, n.Name, n.Host = fmt.Sprintf("legacy:%d", i), fmt.Sprintf("n%d", i), fmt.Sprintf("n%d.example.org", i)
		s.Groups[0].Nodes = append(s.Groups[0].Nodes, n)
	}
	s.Profile.Settings.Failover, s.Profile.Settings.UDP = true, true
	f := &fixture{State: s, up: map[string]bool{}}
	if save(s) != nil || atomic(runtimeDir+"/status", []byte("running")) != nil || atomic(runtimeDir+"/pid", []byte("77")) != nil {
		t.Fatal("store")
	}
	full, oldTest, oldStarts, oldReach, oldLaunch, oldReplace, oldDNS := engine.Full, testNodes, starts, reachable, relaunch, replaceOutbounds, answersDNS
	oldRestore := restoreOutbounds
	restoreOutbounds = func(engine.Profile) {}
	t.Cleanup(func() {
		restoreOutbounds = oldRestore
		engine.Full, testNodes, starts, reachable, relaunch, replaceOutbounds, answersDNS = full, oldTest, oldStarts, oldReach, oldLaunch, oldReplace, oldDNS
	})
	answersDNS = func() bool { f.calls = append(f.calls, "dns"); return f.dns }
	engine.Full = true
	starts = func(n engine.Node) bool { return n.Name != f.bad }
	testNodes = func(nodes []engine.Node) ([]int64, error) {
		var names []string
		ms := make([]int64, len(nodes))
		for i, n := range nodes {
			names = append(names, n.Name)
			if f.up[n.Name] {
				ms[i] = 40
			}
		}
		f.batches = append(f.batches, names)
		if f.during != nil {
			f.during()
		}
		if f.bad != "" && slices.Contains(names, f.bad) {
			return ms, errCore
		}
		return ms, nil
	}
	reachable = func() bool {
		if len(f.later) > 0 {
			now := f.later[0]
			f.later = f.later[1:]
			return now
		}
		return f.core
	}
	relaunch = func() error { f.calls = append(f.calls, "relaunch"); return nil }
	replaceOutbounds = func(p engine.Profile) error {
		f.calls = append(f.calls, "replace "+p.Node.Name)
		return f.replaced
	}
	initAction = func(a ...string) error { f.calls = append(f.calls, a[0]); return nil }
	return f
}

// pass runs one check and says which node is in use afterwards.
func (f *fixture) pass(t *testing.T) string {
	t.Helper()
	f.calls, f.batches = nil, nil
	if err := watch(); err != nil {
		t.Fatal(err)
	}
	// Simulate the wrapper's positive acknowledgment after the core starts.
	if switchPending() && switchFinished(true) != nil {
		t.Fatal("no switch acknowledgment")
	}
	s, err := read()
	if err != nil {
		t.Fatal(err)
	}
	return s.inUse().Node.Name
}

func TestFailover(t *testing.T) {
	f := failoverState(t, 3)
	f.core = true
	if got := f.pass(t); got != "n0" || f.batches != nil || f.calls != nil {
		t.Fatal("a working node was tested or replaced", got, f.batches, f.calls)
	}
	f.core = false
	// Nothing works, so the uplink is down.
	if got := f.pass(t); got != "n0" || f.calls != nil || !slices.Equal(f.batches[0], []string{"n0", "n1", "n2", "n3"}) {
		t.Fatal(got, f.batches, f.calls)
	}
	// The node works again by the time the others are tested.
	f.up, f.later = map[string]bool{"n0": true, "n1": true}, []bool{false, true}
	if got := f.pass(t); got != "n0" || f.calls != nil {
		t.Fatal(got, f.calls)
	}
	// The node works, but the running core still cannot reach it.
	if got := f.pass(t); got != "n0" || !slices.Equal(f.calls, []string{"relaunch"}) || readStandby().Count != 0 {
		t.Fatal(got, f.calls)
	}
	// The first in the list wins, not the fastest or the last.
	f.up = map[string]bool{"n2": true, "n3": true}
	if got := f.pass(t); got != "n2" || !slices.Equal(f.calls, []string{"relaunch"}) || readStandby().Count != 1 {
		t.Fatal(got, f.calls)
	}
	// The choice stays saved, and the page knows about both.
	s, _ := read()
	m := summary(s)
	if s.Profile.Node.Name != "n0" || m["active"] != "n0" || m["standby"] != "legacy:2" || !strings.Contains(report(s), "standby_in_use=true failures=1") {
		t.Fatal(m["active"], m["standby"], report(s))
	}
	// A dead standby gives way to the next one, and the chosen node goes first.
	f.up = map[string]bool{"n3": true}
	if got := f.pass(t); got != "n3" || !slices.Equal(f.batches[0], []string{"n2", "n0", "n1", "n3"}) || readStandby().Count != 1 {
		t.Fatal(got, f.batches)
	}
	f.up = map[string]bool{"n0": true, "n1": true}
	if got := f.pass(t); got != "n0" || !slices.Equal(f.calls, []string{"relaunch"}) || readStandby().Count != 1 {
		t.Fatal(got, f.calls)
	}
}

func TestFailback(t *testing.T) {
	for _, c := range []struct {
		count, calls int
		replaced     error
		want         string
	}{{1, 6, nil, "replace n0"}, {2, 12, nil, "replace n0"}, {9, 120, nil, "replace n0"}, {500, 120, nil, "replace n0"}, {1, 6, errors.New("api"), "replace n0,relaunch"}} {
		f := failoverState(t, 2)
		f.core, f.replaced = true, c.replaced
		if (Standby{Node: f.Groups[0].Nodes[2], Count: c.count}).save() != nil {
			t.Fatal("store")
		}
		f.up = map[string]bool{"n0": true}
		for range 3 {
			f.pass(t)
		}
		// One failure starts the count again.
		f.up = nil
		if got := f.pass(t); got != "n2" || readStandby().Steady != 0 {
			t.Fatal(got, readStandby())
		}
		f.up = map[string]bool{"n0": true}
		for i := 1; i < c.calls; i++ {
			if got := f.pass(t); got != "n2" || f.calls != nil || !slices.Equal(f.batches[0], []string{"n0"}) {
				t.Fatal(c, i, got, f.calls)
			}
		}
		if got := f.pass(t); got != "n0" || strings.Join(f.calls, ",") != c.want || readStandby().Count != c.count {
			t.Fatal(c, got, f.calls)
		}
		if got := f.pass(t); got != "n0" || f.batches != nil {
			t.Fatal("still tests the chosen node")
		}
	}
}

func TestFailoverBatches(t *testing.T) {
	f := failoverState(t, 20)
	f.up = map[string]bool{"n17": true, "n18": true}
	if got := f.pass(t); got != "n17" || len(f.batches) != 3 || len(f.batches[0]) != 8 || len(f.batches[2]) != 5 {
		t.Fatal(got, f.batches)
	}
}

// One node that the core cannot digest must not hide the others.
func TestFailoverBadNode(t *testing.T) {
	f := failoverState(t, 3)
	f.up, f.bad = map[string]bool{"n2": true}, "n1"
	if got := f.pass(t); got != "n2" || len(f.batches) != 5 {
		t.Fatal(got, f.batches)
	}
}

func TestFailbackDNS(t *testing.T) {
	for _, c := range []struct {
		mode string
		dns  bool
		want string
	}{{"udp", true, "replace n0,dns"}, {"udp", false, "replace n0,dns,relaunch"}, {"tcp-after-probe", false, "replace n0"}, {"tcp", false, "replace n0"}} {
		f := failoverState(t, 1)
		f.core, f.dns, f.up = true, c.dns, map[string]bool{"n0": true}
		atomic(runtimeDir+"/dns", []byte(c.mode))
		(Standby{Node: f.Groups[0].Nodes[1], Count: 1, Steady: steadyCalls - 1}).save()
		if got := f.pass(t); got != "n0" || strings.Join(f.calls, ",") != c.want {
			t.Fatal(c, got, f.calls)
		}
	}
}

// Hundreds of dead nodes take minutes. The service may end long before.
func TestWatchEndsWithService(t *testing.T) {
	f := failoverState(t, 40)
	f.during = func() { atomic(runtimeDir+"/pid", []byte("78")) }
	if f.pass(t); len(f.batches) != 1 {
		t.Fatal(len(f.batches))
	}
}

// relaunch must reach the service and nothing else that has its number.
func TestRelaunchSignal(t *testing.T) {
	testState(t)
	script := "trap 'echo again >\"$1\"; exit' USR1\necho ready >\"$1\"\nwhile :; do sleep 0.05; done\n"
	for name, want := range map[string]string{"run": "again", "other": "ready"} {
		if err := os.WriteFile(bundle+"/"+name, []byte(script), 0700); err != nil {
			t.Fatal(err)
		}
		out := runtimeDir + "/" + name + ".out"
		c := exec.Command("sh", bundle+"/"+name, out)
		if err := c.Start(); err != nil {
			t.Fatal(err)
		}
		for range 100 {
			if text(out) == "ready" {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		atomic(runtimeDir+"/pid", []byte(fmt.Sprint(c.Process.Pid)))
		err := relaunch()
		time.Sleep(300 * time.Millisecond)
		_, marked := os.Stat(runtimeDir + "/again")
		if text(out) != want || (err == nil) != (name == "run") || (marked == nil) != (name == "run") {
			t.Fatal(name, text(out), err, marked)
		}
		os.Remove(runtimeDir + "/again")
		c.Process.Kill()
		c.Wait()
	}
	atomic(runtimeDir+"/pid", []byte("0"))
	if relaunch() == nil {
		t.Fatal("pid 0")
	}
}

// A check takes a while. What the user does meanwhile wins.
func TestFailoverStandsBack(t *testing.T) {
	for name, act := range map[string]func(s State){
		"settings": func(s State) { s.Profile.Settings.Mode = "global"; save(s) },
		"node":     func(s State) { s.Profile.Node = s.Groups[0].Nodes[2]; save(s) },
		"removed":  func(s State) { s.Groups[0].Nodes = s.Groups[0].Nodes[:1]; save(s) },
		"stopped":  func(State) { atomic(runtimeDir+"/status", []byte("off")) },
		"restart":  func(State) { atomic(runtimeDir+"/pid", []byte("78")) },
	} {
		f := failoverState(t, 2)
		f.up = map[string]bool{"n1": true}
		f.during = func() { act(f.State) }
		if f.pass(t); f.calls != nil || readStandby().Node.ID != "" {
			t.Fatal(name, f.calls)
		}
	}
	// Another change is under way. The next check comes soon enough.
	f := failoverState(t, 2)
	f.up = map[string]bool{"n1": true}
	unlock, err := lock("control")
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	if watch() == nil || f.calls != nil {
		t.Fatal("switched during another change")
	}
}

func TestProtectLiveStandby(t *testing.T) {
	f := failoverState(t, 2)
	n := f.Groups[0].Nodes[1]
	n.ID = "backup:1"
	f.Groups = append(f.Groups, Subscription{ID: "backup", Nodes: []engine.Node{n}})
	manual := f.Groups[0].Nodes[2]
	manual.ID = "manual2"
	f.Manual = []engine.Node{manual}
	if save(f.State) != nil {
		t.Fatal("store")
	}
	drop := Request{Action: "deleteGroup", Group: "backup"}
	remove := Request{Action: "deleteNode", ID: manual.ID}
	for _, c := range []struct {
		node engine.Node
		req  Request
	}{{n, drop}, {manual, remove}} {
		if (Standby{Node: c.node}).save() != nil {
			t.Fatal("standby")
		}
		before := text(home + "/state.json")
		if _, err := change(c.req); err == nil || err.Error() != "inUse" || text(home+"/state.json") != before {
			t.Fatal("removed a live standby", c.req.Action, err)
		}
	}
	// Once traffic has moved away, deletion is allowed again.
	if (Standby{}).save() != nil {
		t.Fatal("clear")
	}
	for _, req := range []Request{drop, remove} {
		if _, err := change(req); err != nil {
			t.Fatal(req.Action, err)
		}
	}
}

func TestStandbyMissingFromSubscription(t *testing.T) {
	f := failoverState(t, 1)
	n := f.Groups[0].Nodes[1]
	f.Groups[0].Nodes = f.Groups[0].Nodes[:1]
	f.up[n.Name] = true
	if save(f.State) != nil || (Standby{Node: n}).save() != nil {
		t.Fatal("store")
	}
	for _, action := range []string{"detail", "try", "use"} {
		_, err := change(Request{Action: action, ID: n.ID})
		if (err != nil) != (action == "use") {
			t.Fatal(action, err)
		}
	}
}

func TestFailoverOff(t *testing.T) {
	for name, act := range map[string]func(s *State){
		"off":   func(s *State) { s.Profile.Settings.Failover = false },
		"small": func(*State) { engine.Full = false },
		"idle":  func(*State) { atomic(runtimeDir+"/status", []byte("starting")) },
	} {
		f := failoverState(t, 2)
		f.up = map[string]bool{"n1": true}
		act(&f.State)
		save(f.State)
		if f.pass(t); f.calls != nil || f.batches != nil {
			t.Fatal(name, f.calls)
		}
	}
}

func rendered(t *testing.T) (string, []string) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdout
	os.Stdout = w
	err = render("192.168.37.1", false)
	os.Stdout = old
	w.Close()
	if err != nil {
		t.Fatal(err)
	}
	out := make([]byte, 4096)
	n, _ := r.Read(out)
	return text(runtimeDir + "/config.json"), strings.Fields(string(out[:n]))
}

func TestRenderStandby(t *testing.T) {
	f := failoverState(t, 2)
	config, options := rendered(t)
	if !strings.Contains(config, `"node.example.org"`) || !strings.Contains(config, runtimeDir+`/api"`) || !strings.Contains(config, `"proxy@1"`) || options[5] != "true" {
		t.Fatal(options, config)
	}
	(Standby{Node: f.Groups[0].Nodes[1]}).save()
	if config, _ = rendered(t); strings.Contains(config, `"node.example.org"`) || strings.Count(config, `"n1.example.org"`) != 3 {
		t.Fatal(config)
	}
	// With failover off nothing of this applies.
	for _, full := range []bool{true, false} {
		engine.Full = full
		f.Profile.Settings.Failover = !full
		save(f.State)
		if config, options = rendered(t); !strings.Contains(config, `"node.example.org"`) || strings.Contains(config, `"api"`) || strings.Contains(config, "proxy@") || options[5] != "false" {
			t.Fatal(full, options, config)
		}
	}
}

func TestUseAndTry(t *testing.T) {
	f := failoverState(t, 2)
	// apply looks for the tools of the firewall if UDP is on.
	f.Profile.Settings.UDP = false
	save(f.State)
	f.up = map[string]bool{"n1": true}
	for id, want := range map[string]int64{"legacy:1": 40, "legacy:2": 0} {
		if m, err := change(Request{Action: "try", ID: id}); err != nil || m["ms"] != want {
			t.Fatal(id, m, err)
		}
	}
	use := func(id, want, node string) M {
		t.Helper()
		f.calls = nil
		m, err := change(Request{Action: "use", ID: id, Options: engine.Settings{Mode: "global"}})
		if err != nil {
			t.Fatal(err)
		}
		s, _ := read()
		if got := strings.Join(f.calls, ","); got != want || s.Profile.Node.Name != node || s.Profile.Settings.Selected != id || s.Profile.Settings.Mode != "split" || readStandby().Node.ID != "" {
			t.Fatal(id, got, s.Profile)
		}
		return m
	}
	marker := func() { atomic(runtimeDir+"/geo", []byte("")) }
	marker()
	if m := use("legacy:1", "disable,relaunch", "n1"); m["restarting"] != true {
		t.Fatal(m)
	}
	if m := use("legacy:1", "disable", "n1"); m["restarting"] != false {
		t.Fatal("same node again")
	}
	// On a standby node, choosing the usual one ends that at once.
	(Standby{Node: f.Groups[0].Nodes[2]}).save()
	use("legacy:1", "disable,relaunch", "n1")
	relaunch = func() error { return errors.New("service") }
	use("legacy:2", "disable,restart", "n2")
	relaunch = func() error { f.calls = append(f.calls, "relaunch"); return nil }
	// Before the rules are in place there is nothing to keep.
	atomic(runtimeDir+"/status", []byte("starting"))
	use("legacy:1", "disable,restart", "n1")
	// A second choice while the core starts again must not take the rules down, nor
	// must rule files that wait to be applied.
	atomic(runtimeDir+"/lan", []byte("192.168.8.1"))
	use("legacy:2", "disable,relaunch", "n2")
	atomic(runtimeDir+"/status", []byte("running"))
	atomic(runtimeDir+"/geo", []byte("other"))
	use("legacy:1", "disable,relaunch", "n1")
	marker()
	atomic(runtimeDir+"/status", []byte("off"))
	use("legacy:2", "disable", "n2")
	if _, err := change(Request{Action: "use", ID: "none"}); err != errNode {
		t.Fatal(err)
	}
	// Other settings need the full restart, and so does everything on an E750.
	atomic(runtimeDir+"/status", []byte("running"))
	apply := func(want string, edit func(o *engine.Settings)) {
		t.Helper()
		s, _ := read()
		f.calls = nil
		edit(&s.Profile.Settings)
		if _, err := change(Request{Action: "apply", Options: s.Profile.Settings}); err != nil || strings.Join(f.calls, ",") != want {
			t.Fatal(err, f.calls, want)
		}
	}
	apply("disable,relaunch", func(o *engine.Settings) { o.Selected = "legacy:1" })
	apply("disable,restart", func(o *engine.Settings) { o.Failover = false })
	apply("disable,restart", func(o *engine.Settings) { o.Selected, o.Mode = "legacy:2", "global" })
	engine.Full = false
	apply("disable,restart", func(o *engine.Settings) { o.Selected = "legacy:1" })
	for _, action := range []string{"use", "try"} {
		if _, err := change(Request{Action: action, ID: "legacy:1"}); err != errNode {
			t.Fatal(action, err)
		}
	}
	s, _ := read()
	b, _ := json.Marshal(summary(s))
	if !strings.Contains(string(b), `"full":false`) || !strings.Contains(string(b), `"standby":""`) {
		t.Fatal(string(b))
	}
}

func TestSwitchAcknowledgment(t *testing.T) {
	f := failoverState(t, 2)
	f.up["n1"] = true
	if err := watch(); err != nil {
		t.Fatal(err)
	}
	s, _ := read()
	event := lastSwitch()
	if s.forRender().Node.Name != "n1" || s.inUse().Node.Name != "n0" || summary(s)["standby"] != "" ||
		event.Result != "pending" || event.Reason != "failover" || event.At == 0 {
		t.Fatal("pending switch advertised as active", event)
	}
	if err := watch(); err != nil || len(f.calls) != 1 {
		t.Fatal("duplicate relaunch while switching", f.calls)
	}
	if switchFinished(false) != nil || switchPending() || s.forRender().Node.Name != "n0" || lastSwitch().Result != "failed" {
		t.Fatal("failed launch changed the confirmed node", lastSwitch())
	}
	if got := f.pass(t); got != "n1" || lastSwitch().Result != "ok" {
		t.Fatal(got, lastSwitch())
	}
	f.up = map[string]bool{"n2": true}
	relaunch = func() error { return errors.New("service") }
	if watch() == nil || switchPending() || s.inUse().Node.Name != "n1" || lastSwitch().Result != "failed" {
		t.Fatal("failed relaunch changed standby", lastSwitch())
	}
	f.core, f.replaced = true, errors.New("api")
	f.up = map[string]bool{"n0": true}
	b := readStandby()
	b.Steady = steadyCalls - 1
	if b.save() != nil || watch() == nil || switchPending() || s.inUse().Node.Name != "n1" ||
		lastSwitch().Reason != "failback" || lastSwitch().Result != "failed" {
		t.Fatal("failed recovery cleared standby", lastSwitch())
	}
}

func TestWatchDoesNotCompeteWithManualTestOrUpgrade(t *testing.T) {
	f := failoverState(t, 2)
	f.up["n1"] = true
	unlock, err := lock("test")
	if err != nil {
		t.Fatal(err)
	}
	if got := f.pass(t); got != "n0" || len(f.batches) != 0 || lastSwitch().Reason != "" {
		t.Fatal("concurrent automatic test", got, f.batches, lastSwitch())
	}
	unlock()
	f.during = func() {
		if release, err := lock("test"); err == nil {
			release()
			t.Fatal("probe failed to take test lock")
		}
	}
	if got := f.pass(t); got != "n1" {
		t.Fatal("did not resume", got)
	}
	f.core = true
	f.up["n0"] = true
	unlock, err = lock("test")
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	if got := f.pass(t); got != "n1" || len(f.batches) != 0 || readStandby().Steady != 0 {
		t.Fatal("concurrent failback test", got, f.batches)
	}
}

func TestFailoverSelection(t *testing.T) {
	f := failoverState(t, 10)
	f.Manual = []engine.Node{f.Groups[0].Nodes[10].Renamed("n10")}
	f.Groups[0].Nodes = f.Groups[0].Nodes[:10]
	f.Profile.Settings.FailoverGroup = "manual"
	if save(f.State) != nil {
		t.Fatal("store")
	}
	f.up = map[string]bool{"n1": true, "n10": true}
	if got := f.pass(t); got != "n10" || !slices.Equal(f.batches[0], []string{"n0", "n10"}) {
		t.Fatal("manual group restriction", got, f.batches)
	}

	f = failoverState(t, 10)
	f.Profile.Settings.FailoverGroup = f.Groups[0].ID
	f.Profile.Settings.FailoverFast = true
	if save(f.State) != nil {
		t.Fatal("store")
	}
	testNodes = func(nodes []engine.Node) ([]int64, error) {
		ms := make([]int64, len(nodes))
		for i, node := range nodes {
			switch node.Name {
			case "n1":
				ms[i] = 30
			case "n10":
				ms[i] = 5
			}
		}
		return ms, nil
	}
	if got := f.pass(t); got != "n10" {
		t.Fatal("missed faster node in later batch", got)
	}
}

func TestUplinkClassification(t *testing.T) {
	f := failoverState(t, 1)
	old := hasUplink
	t.Cleanup(func() { hasUplink = old })
	for up, want := range map[bool]string{false: "uplink", true: "noCandidate"} {
		hasUplink = func() bool { return up }
		if got := f.pass(t); got != "n0" || len(f.calls) != 0 || lastSwitch().Reason != want || lastSwitch().Result != "failed" {
			t.Fatal("unexpected change without viable candidates", got, lastSwitch())
		}
	}
}

func TestUseRollbackOnFailedRestart(t *testing.T) {
	f := failoverState(t, 2)
	previous := Standby{Node: f.Groups[0].Nodes[1], Count: 3, Steady: 5}
	if previous.save() != nil {
		t.Fatal("store")
	}
	relaunch = func() error { return errors.New("service") }
	initAction = func(args ...string) error {
		if args[0] == "restart" {
			return errors.New("service")
		}
		return nil
	}
	if _, err := change(Request{Action: "use", ID: "legacy:2"}); err == nil {
		t.Fatal("accepted failed switch")
	}
	s, err := read()
	if err != nil || s.Profile != f.Profile || readStandby() != previous || s.inUse().Node.Name != "n1" {
		t.Fatal("lost previously confirmed node or recovery counters")
	}
}

func TestFailbackUndoOnDNSFailure(t *testing.T) {
	f := failoverState(t, 1)
	f.core, f.up["n0"] = true, true
	b := Standby{Node: f.Groups[0].Nodes[1], Count: 1, Steady: steadyCalls - 1}
	if b.save() != nil || atomic(runtimeDir+"/dns", []byte("udp")) != nil {
		t.Fatal("store")
	}
	restoreOutbounds = func(engine.Profile) { f.calls = append(f.calls, "undo") }
	relaunch = func() error {
		f.calls = append(f.calls, "relaunch")
		return errors.New("service")
	}
	if watch() == nil || strings.Join(f.calls, ",") != "replace n0,dns,undo,relaunch" ||
		switchPending() || readStandby() != b || lastSwitch().Result != "failed" {
		t.Fatal("failed DNS verification left a partial change", f.calls, lastSwitch())
	}
}
