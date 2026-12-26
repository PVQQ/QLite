package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"qlite/internal/engine"
)

// The service calls watch every 30 seconds while failover is on. A node counts as
// down after three failed tests in a row. The node in use gets more time than one
// that is only being considered. With 250 ms of delay and 20% loss each way, more
// than one test in four on a good node takes longer than 6 seconds.
//
// The chosen node comes back into use after it passed the test in several calls in
// a row. That number doubles each time it fails again, so an unstable node does
// not move the traffic back and forth.
const (
	tries       = 3
	patience    = 10 * time.Second
	steadyCalls = 6
	maxSteady   = 120
	testsAtOnce = 8
)

var retryPause = 3 * time.Second

// Standby is what the service uses instead of the chosen node. It lives in memory
// until the service stops.
type Standby struct {
	Node   engine.Node
	Steady int
	Count  int
}

func readStandby() (b Standby) {
	raw, _ := os.ReadFile(runtimeDir + "/standby")
	_ = json.Unmarshal(raw, &b)
	return b
}
func (b Standby) save() error {
	raw, err := json.Marshal(b)
	if err != nil {
		return errDisk
	}
	return atomic(runtimeDir+"/standby", raw)
}

// Pending changes are visible to the renderer but do not count as active.
// Only the service that has confirmed its listeners may promote a pending node.
type pendingSwitch struct {
	Standby
	Reason string
	At     int64
}

type switchEvent struct {
	At     int64  `json:"at"`
	Reason string `json:"reason"`
	Result string `json:"result"`
}

func switchPending() bool {
	_, err := os.Stat(runtimeDir + "/standby.pending")
	return err == nil
}

func readSwitch() (p pendingSwitch, ok bool) {
	raw, err := os.ReadFile(runtimeDir + "/standby.pending")
	ok = err == nil && json.Unmarshal(raw, &p) == nil
	return p, ok
}

func lastSwitch() switchEvent {
	if p, ok := readSwitch(); ok {
		return switchEvent{At: p.At, Reason: p.Reason, Result: "pending"}
	}
	var last switchEvent
	raw, _ := os.ReadFile(runtimeDir + "/last-switch")
	_ = json.Unmarshal(raw, &last)
	return last
}

func noteSwitch(reason string, err error) {
	event := switchEvent{At: time.Now().Unix(), Reason: reason, Result: "ok"}
	if err != nil {
		event.Result = "failed"
	}
	// No host, node ID, group, or error text in the event ring.
	raw, _ := json.Marshal(event)
	_ = atomic(runtimeDir+"/last-switch", raw)
	record(reason, err)
}

func switchFinished(ok bool) error {
	path := runtimeDir + "/standby.pending"
	p, exists := readSwitch()
	if !exists {
		return errors.New("service")
	}
	if ok {
		// Standby fields are embedded; renaming cannot leave a half-written copy.
		if err := os.Rename(path, runtimeDir+"/standby"); err != nil {
			return errDisk
		}
		noteSwitch(p.Reason, nil)
		return nil
	}
	if err := os.Remove(path); err != nil {
		return errDisk
	}
	noteSwitch(p.Reason, errors.New("service"))
	return nil
}

func stageSwitch(next Standby, reason string) error {
	if switchPending() {
		return errors.New("busy")
	}
	raw, err := json.Marshal(pendingSwitch{Standby: next, Reason: reason, At: time.Now().Unix()})
	if err != nil || atomic(runtimeDir+"/standby.pending", raw) != nil {
		noteSwitch(reason, errDisk)
		return errDisk
	}
	return nil
}

func launchPending() error {
	err := relaunch()
	if err != nil {
		_ = switchFinished(false)
	}
	return err
}

func queueSwitch(next Standby, reason string) error {
	if err := stageSwitch(next, reason); err != nil {
		return err
	}
	return launchPending()
}

func (s State) forRender() engine.Profile {
	if next, ok := readSwitch(); ok && engine.Full && s.Profile.Settings.Failover {
		p := s.Profile
		if next.Node.ID != "" {
			p.Node, p.Settings.Selected = next.Node, next.Node.ID
		}
		return p
	}
	return s.inUse()
}

// inUse returns what the core works with, which differs from the saved profile
// while a standby node replaces the chosen one.
func (s State) inUse() engine.Profile {
	p := s.Profile
	if n := readStandby().Node; engine.Full && p.Settings.Failover && n.ID != "" {
		p.Node, p.Settings.Selected = n, n.ID
	}
	return p
}

// onStandby is true while the core works with another node than the chosen one.
func (s State) onStandby() bool { return active() && s.inUse().Node.ID != s.Profile.Node.ID }

// relaunch asks the service to start the core again. The firewall rules stay, so
// nothing leaves without the proxy meanwhile.
var relaunch = func() error { return signalService("again") }

func signalService(marker string) error {
	pid, err := strconv.Atoi(text(runtimeDir + "/pid"))
	if err != nil || pid < 2 {
		return errors.New("service")
	}
	// After a crash the number may belong to something else, which the signal would end.
	if line, _ := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid)); !strings.Contains(string(line), bundle+"/run\x00") {
		return errors.New("service")
	}
	if err := atomic(runtimeDir+"/"+marker, nil); err != nil {
		return err
	}
	if syscall.Kill(pid, syscall.SIGUSR1) != nil {
		os.Remove(runtimeDir + "/" + marker)
		return errors.New("service")
	}
	return nil
}

var answersDNS = func() bool { return udpDNSAnswers("127.0.0.1:19533", 2, 2*time.Second) }

var reachable = func() bool {
	for i := range tries {
		if i > 0 {
			time.Sleep(retryPause)
		}
		if _, err := engine.Check("tcp4", "127.0.0.1:19533", patience); err == nil {
			return true
		}
	}
	return false
}

func coreAPI(command string, args ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	argv := append([]string{"api", command, "--server=unix:" + runtimeDir + "/api"}, args...)
	return exec.CommandContext(ctx, bundle+"/xray", argv...).Run()
}

// A rejected API change can have affected just some of the balancers.
// The first outbounds still exist until the core exits. Select them again
// while the wrapper prepares a replacement, even if relaunch later fails.
var restoreOutbounds = func(p engine.Profile) {
	p.Settings.DNSTCP = text(runtimeDir+"/dns") != "udp"
	_, targets := p.Replacement()
	for tag := range targets {
		_ = coreAPI("bo", "-b", tag, tag+"@1")
	}
}

// replaceOutbounds gives the running core another node. Connections that exist
// already stay with the old one until they end, so its outbounds stay, too.
var replaceOutbounds = func(p engine.Profile) error {
	p.Settings.DNSTCP = text(runtimeDir+"/dns") != "udp"
	outbounds, targets := p.Replacement()
	b, err := json.Marshal(M{"outbounds": outbounds})
	path := runtimeDir + "/outbounds.json"
	if err != nil || atomic(path, b) != nil {
		return errDisk
	}
	defer os.Remove(path)
	if err := coreAPI("ado", path); err != nil {
		return err
	}
	for balancer, target := range targets {
		if err := coreAPI("bo", "-b", balancer, target); err != nil {
			restoreOutbounds(p)
			return err
		}
	}
	return nil
}

// commit runs fn unless the settings changed or the service ended since s was read.
func (s State) commit(pid string, fn func() error) error {
	unlock, err := lock("control")
	if err != nil {
		return err
	}
	defer unlock()
	now, err := read()
	if err != nil {
		return err
	}
	// A candidate can be removed while the probes run outside the lock.
	if switchPending() || now.Profile != s.Profile || !slices.Equal(now.all(), s.all()) ||
		text(runtimeDir+"/pid") != pid || text(runtimeDir+"/status") != "running" {
		return nil
	}
	return fn()
}

// Connecting a local UDP socket asks the kernel for a route. No packet is
// sent directly to the Internet. A route does not prove Internet reachability.
var hasUplink = func() bool {
	conn, err := net.Dial("udp4", "1.1.1.1:53")
	if err != nil {
		return false
	}
	conn.Close()
	return true
}

func (s State) candidates(standby Standby) []engine.Node {
	chosen := s.Profile.Node
	nodes := []engine.Node{s.inUse().Node}
	if standby.Node.ID != "" {
		// A recovered primary always has priority over a different standby.
		nodes = append(nodes, chosen)
	}
	var pool []engine.Node
	switch id := s.Profile.Settings.FailoverGroup; id {
	case "":
		pool = s.all()
	case "manual":
		pool = s.Manual
	default:
		if group := s.group(id); group != nil {
			pool = group.Nodes
		}
	}
	for _, n := range pool {
		if n.ID != chosen.ID && n.ID != standby.Node.ID {
			nodes = append(nodes, n)
		}
	}
	return nodes
}

func (s State) moveTo(pid string, standby Standby, n engine.Node) error {
	return s.commit(pid, func() error {
		next := Standby{Node: n, Count: standby.Count}
		if standby.Node.ID == "" {
			next.Count++
		}
		if n.ID == s.Profile.Node.ID {
			next.Node = engine.Node{}
			return queueSwitch(next, "failback")
		}
		return queueSwitch(next, "failover")
	})
}

// The controller uses this same nonblocking lock for manual probes and
// upgrades. Contention must not count as a failed node or trigger failback.
func watchProbes(pid string, batch []engine.Node) ([]int64, bool) {
	unlock, err := lock("test")
	if err != nil {
		return nil, false
	}
	defer unlock()
	if text(runtimeDir+"/pid") != pid {
		return nil, false
	}
	ms, err := testNodes(batch)
	if err == nil {
		return ms, true
	}
	// One node that Xray refuses must not hide the others.
	ms = make([]int64, len(batch))
	for i, n := range batch {
		if text(runtimeDir+"/pid") != pid {
			return nil, false
		}
		if one, err := testNodes([]engine.Node{n}); err == nil {
			ms[i] = one[0]
		}
	}
	return ms, true
}

func watch() error {
	s, err := read()
	if err != nil || !engine.Full || !s.Profile.Settings.Failover || switchPending() || text(runtimeDir+"/status") != "running" {
		return err
	}
	pid, standby := text(runtimeDir+"/pid"), readStandby()
	if reachable() {
		if standby.Node.ID == "" {
			return nil
		}
		return s.comeBack(pid, standby)
	}
	nodes := s.candidates(standby)
	var best engine.Node
	var bestMS int64
	for start := 0; start < len(nodes); start += testsAtOnce {
		// With hundreds of dead nodes this takes minutes. Do not outlive the service.
		if text(runtimeDir+"/pid") != pid {
			return nil
		}
		batch := nodes[start:min(start+testsAtOnce, len(nodes))]
		ms, ok := watchProbes(pid, batch)
		if !ok {
			return nil
		}
		for i, n := range batch {
			if ms[i] <= 0 {
				continue
			}
			if start+i == 0 {
				if reachable() {
					return nil
				}
				// The node is fine, but the running core cannot reach it.
				return s.commit(pid, func() error {
					return queueSwitch(standby, "recover")
				})
			}
			if !s.Profile.Settings.FailoverFast || n.ID == s.Profile.Node.ID {
				return s.moveTo(pid, standby, n)
			}
			if bestMS == 0 || ms[i] < bestMS {
				best, bestMS = n, ms[i]
			}
		}
	}
	if bestMS != 0 {
		// A full scan can take a while. Do not disturb a node that recovered.
		if len(nodes) > testsAtOnce && reachable() {
			return nil
		}
		return s.moveTo(pid, standby, best)
	}
	reason := "noCandidate"
	if !hasUplink() {
		reason = "uplink"
	}
	return s.commit(pid, func() error {
		noteSwitch(reason, errors.New("unreachable"))
		return nil
	})
}

func (s State) comeBack(pid string, standby Standby) error {
	unlock, err := lock("test")
	if err != nil {
		return nil
	}
	ms, err := testNodes([]engine.Node{s.Profile.Node})
	unlock()
	if err != nil {
		return err
	}
	return s.commit(pid, func() error {
		standby.Steady++
		if ms[0] == 0 {
			standby.Steady = 0
		}
		if standby.Steady < min(steadyCalls<<min(max(standby.Count, 1)-1, 8), maxSteady) {
			return standby.save()
		}
		// Reserve the next state before changing anything in the core.
		if err := stageSwitch(Standby{Count: standby.Count}, "failback"); err != nil {
			return err
		}
		if replaceOutbounds(s.Profile) != nil {
			return launchPending()
		}
		if text(runtimeDir+"/dns") == "udp" && !answersDNS() {
			restoreOutbounds(s.Profile)
			return launchPending()
		}
		if err := switchFinished(true); err != nil {
			restoreOutbounds(s.Profile)
			_ = switchFinished(false)
			return err
		}
		followIPv6()
		return nil
	})
}
