package main

import (
	"encoding/json"
	"errors"
	"fmt"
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
var relaunch = func() error {
	pid, err := strconv.Atoi(text(runtimeDir + "/pid"))
	if err != nil || pid < 2 {
		return errors.New("service")
	}
	// After a crash the number may belong to something else, which the signal would end.
	if line, _ := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid)); !strings.Contains(string(line), bundle+"/run\x00") {
		return errors.New("service")
	}
	if err := atomic(runtimeDir+"/again", nil); err != nil {
		return err
	}
	if syscall.Kill(pid, syscall.SIGUSR1) != nil {
		os.Remove(runtimeDir + "/again")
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
	api := func(args ...string) error {
		return exec.Command(bundle+"/xray", append([]string{"api", args[0], "--server=unix:" + runtimeDir + "/api"}, args[1:]...)...).Run()
	}
	if err := api("ado", path); err != nil {
		return err
	}
	for balancer, target := range targets {
		if err := api("bo", "-b", balancer, target); err != nil {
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
	if now.Profile != s.Profile || !slices.Equal(now.all(), s.all()) ||
		text(runtimeDir+"/pid") != pid || text(runtimeDir+"/status") != "running" {
		return nil
	}
	return fn()
}

func watch() error {
	s, err := read()
	if err != nil || !engine.Full || !s.Profile.Settings.Failover || text(runtimeDir+"/status") != "running" {
		return err
	}
	pid, chosen, standby := text(runtimeDir+"/pid"), s.Profile.Node, readStandby()
	if reachable() {
		if standby.Node.ID == "" {
			return nil
		}
		return s.comeBack(pid, standby)
	}
	// The node in use comes first. If it passes now, or if nothing does, the
	// uplink was the problem. Then the chosen node, then all others in the order
	// of the list on the page.
	nodes := []engine.Node{s.inUse().Node}
	if standby.Node.ID != "" {
		nodes = append(nodes, chosen)
	}
	seen := map[string]bool{chosen.ID: true, standby.Node.ID: true}
	for _, n := range s.all() {
		if !seen[n.ID] {
			nodes = append(nodes, n)
		}
	}
	for start := 0; start < len(nodes); start += testsAtOnce {
		// With hundreds of dead nodes this takes minutes. Do not outlive the service.
		if text(runtimeDir+"/pid") != pid {
			return nil
		}
		batch := nodes[start:min(start+testsAtOnce, len(nodes))]
		ms, err := testNodes(batch)
		if err != nil {
			// One node that Xray refuses must not hide the others.
			ms = make([]int64, len(batch))
			for i, n := range batch {
				if one, err := testNodes([]engine.Node{n}); err == nil {
					ms[i] = one[0]
				}
			}
		}
		for i, n := range batch {
			if ms[i] == 0 {
				continue
			}
			if start+i == 0 {
				if reachable() {
					return nil
				}
				// The node is fine, but the running core cannot reach it.
				return s.commit(pid, func() error {
					err := relaunch()
					record("recover", err)
					return err
				})
			}
			return s.commit(pid, func() error {
				next := Standby{Node: n, Count: standby.Count}
				if standby.Node.ID == "" {
					next.Count++
				}
				if n.ID == chosen.ID {
					next.Node = engine.Node{}
				}
				err := next.save()
				if err == nil {
					err = relaunch()
				}
				record("failover", err)
				return err
			})
		}
	}
	return nil
}

func (s State) comeBack(pid string, standby Standby) error {
	ms, err := testNodes([]engine.Node{s.Profile.Node})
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
		err := Standby{Count: standby.Count}.save()
		// A node that drops UDP DNS needs a core that asks over TCP alone. Finding
		// that out is part of every start.
		if err == nil && (replaceOutbounds(s.Profile) != nil || (text(runtimeDir+"/dns") == "udp" && !answersDNS())) {
			err = relaunch()
		} else if err == nil {
			followIPv6()
		}
		record("failback", err)
		return err
	})
}
