// Q Lite is a short-lived control tool. Only Xray and its procd wrapper stay up.
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"qlite/internal/engine"
	"strings"
	"syscall"
	"time"
)

type M = map[string]any
type State struct {
	Groups  []Subscription
	Manual  []engine.Node
	Profile engine.Profile
	Geo     string
}

var home = "/etc/q-lite"
var runtimeDir = "/var/run/q-lite"

const service = "/etc/init.d/q-lite"

type Request struct {
	Group   string          `json:"group"`
	Name    string          `json:"name"`
	Action  string          `json:"action"`
	ID      string          `json:"id"`
	Node    engine.Node     `json:"node"`
	Source  string          `json:"source"`
	Options engine.Settings `json:"options"`
}

var errDisk = errors.New("disk")

func atomic(path string, data []byte) error {
	f, e := os.CreateTemp(filepath.Dir(path), ".new-")
	if e != nil {
		return errDisk
	}
	defer os.Remove(f.Name())
	if _, e = f.Write(data); e == nil {
		e = f.Sync()
	}
	if ce := f.Close(); e == nil {
		e = ce
	}
	if e != nil || os.Rename(f.Name(), path) != nil {
		return errDisk
	}
	return nil
}
func save(s State) error {
	b, e := json.Marshal(s)
	if e != nil {
		return errDisk
	}
	return atomic(home+"/state.json", b)
}
func read() (s State, err error) {
	b, e := os.ReadFile(home + "/state.json")
	if os.IsNotExist(e) {
		s.Profile.Settings = engine.Defaults()
		return s, nil
	}
	var saved struct {
		State
		URL     string
		Nodes   []engine.Node
		Updated int64
	}
	if e != nil || json.Unmarshal(b, &saved) != nil {
		return State{}, errDisk
	}
	s = saved.State
	s.Profile.Settings.Upgrade()
	if len(s.Groups) == 0 && (saved.URL != "" || len(saved.Nodes) > 0) {
		s.migrate(saved.URL, saved.Nodes, saved.Updated)
	}
	return s, nil
}
func text(path string) string { b, _ := os.ReadFile(path); return strings.TrimSpace(string(b)) }
func summary(s State) M {
	nodes, groups := []M{}, []M{}
	// Most nodes are of the same kind, which the page need not repeat.
	add := func(n engine.Node, m M) {
		m["id"], m["name"] = n.ID, n.Name
		if !n.Classic() {
			m["protocol"] = n.Protocol()
		}
		if n.Slow() {
			m["slow"] = true
		}
		nodes = append(nodes, m)
	}
	current := s.Profile.Node
	found := false
	for _, g := range s.Groups {
		groups = append(groups, M{"id": g.ID, "name": g.Name, "count": len(g.Nodes), "updated": g.Updated})
		for _, n := range g.Nodes {
			add(n, M{"group": g.ID})
			if n.ID == current.ID {
				found = true
				current.Name = n.Name
			}
		}
	}
	for _, n := range s.Manual {
		add(n, M{"group": "manual", "manual": true})
		if n.ID == current.ID {
			found = true
			current.Name = n.Name
		}
	}
	if current.ID != "" && !found {
		add(current, M{"group": "snapshot", "snapshot": true})
	}
	v := text(runtimeDir + "/status")
	if v == "" {
		v = "off"
	}
	geo := geoInfo(s)
	standby := ""
	if n := s.inUse().Node; n.ID != s.Profile.Node.ID && v == "running" {
		standby = n.ID
		// It may have left the subscription meanwhile.
		if saved, _ := s.node(n.ID); saved.ID == "" {
			add(n, M{"group": "snapshot", "snapshot": true})
		}
	}
	return M{
		"lastSwitch": lastSwitch(),
		"standby":    standby,
		"geoPending": active() && text(runtimeDir+"/geo") != geo.marker(s.Geo),
		"full":       engine.Full,
		"upgrade":    upgradeStatus(),
		"version":    version, "core": coreVersion, "geo": geo, "customGeo": s.Geo != "",
		"groups": groups, "nodes": nodes,
		"options": s.Profile.Settings, "active": current.Name, "status": v, "ipv6": ipv6State(),
	}
}

var initAction = func(args ...string) error {
	c := exec.Command(service, args...)
	c.Env = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "HOME=/root"}
	if c.Run() != nil {
		return errors.New("service")
	}
	return nil
}

// entryError names an entry of the user's lists that cannot be used.
type entryError struct{ key, value string }

func (e entryError) Error() string { return e.key }

// rules returns the folder of the rule files in use.
func (s State) rules() string {
	if s.Geo == "a" || s.Geo == "b" {
		return home + "/geo-" + s.Geo
	}
	return bundle
}

func (s State) badEntry(o engine.Settings) string {
	return o.BadEntry(func(name string) ([]byte, error) { return os.ReadFile(s.rules() + "/" + name) })
}

func change(req Request) (M, error) {
	// Removing transparent forwarding must work even if state.json is broken.
	if req.Action == "stop" {
		if err := initAction("stop"); err != nil {
			return nil, err
		}
	}
	s, e := read()
	if e != nil {
		if req.Action == "state" || req.Action == "stop" {
			s.Profile.Settings = engine.Defaults()
			m := summary(s)
			m["stateError"] = true
			return m, nil
		}
		return nil, e
	}
	switch req.Action {
	case "state", "stop":
		return summary(s), nil
	case "diagnostics":
		return deviceInfo(), nil
	case "backup":
		return exportBackup(s, req)
	case "restore":
		return restoreBackup(req)
	case "report":
		return M{"report": report(s)}, nil
	case "detail":
		n, manual := s.inspectNode(req.ID)
		if n.ID == "" {
			return nil, errNode
		}
		return M{"node": n, "manual": manual, "protocol": n.Protocol(), "classic": n.Classic(), "slow": n.Slow()}, nil
	case "subscription", "renameGroup", "deleteGroup":
		return s.manageGroup(req)
	case "saveNode":
		id, err := s.saveNode(req.ID, req.Node)
		if err != nil {
			return nil, err
		}
		m := summary(s)
		m["focus"] = id
		return m, nil
	case "deleteNode":
		if err := s.deleteNode(req.ID); err != nil {
			return nil, err
		}
	case "import":
		return s.importSource(req)
	case "try":
		n, _ := s.inspectNode(req.ID)
		if n.ID == "" || !engine.Full {
			return nil, errNode
		}
		ms, e := testNodes([]engine.Node{n})
		if e != nil {
			return nil, e
		}
		return M{"ms": ms[0]}, nil
	case "use":
		// Changes only the node, whatever else is being edited on the page.
		n, _ := s.node(req.ID)
		if n.ID == "" || !engine.Full {
			return nil, errNode
		}
		profile := engine.Profile{Node: n, Settings: s.Profile.Settings}
		profile.Settings.Selected = n.ID
		restarting := active() && (needsRestart(s, profile) || readStandby().Node.ID != "")
		if e := applyProfile(s, profile, req.Action, restarting); e != nil {
			return nil, e
		}
		s.Profile = profile
		m := summary(s)
		m["restarting"] = restarting
		return m, nil
	case "apply", "start":
		if engine.Full {
			// Name the line. The E750 only takes domains and says so.
			switch bad := s.badEntry(req.Options); bad {
			case "":
			case engine.TooMany:
				return nil, errors.New("listSize")
			default:
				return nil, entryError{"entry", bad}
			}
		}
		n, _ := s.node(req.Options.Selected)
		if id := req.Options.FailoverGroup; id != "" && id != "manual" && s.group(id) == nil {
			return nil, errGroup
		}
		if n.ID == "" || !req.Options.Valid() {
			return nil, engine.ErrSettings
		}
		if req.Options.UDP {
			// Either can provide TPROXY. The service finds out which one does.
			_, ipt := exec.LookPath("iptables")
			_, nft := exec.LookPath("nft")
			if _, ip := exec.LookPath("ip"); ip != nil || (ipt != nil && nft != nil) {
				return nil, errors.New("udp")
			}
		}
		profile := engine.Profile{Node: n, Settings: req.Options}
		restarting := active() && needsRestart(s, profile)
		if e := applyProfile(s, profile, req.Action, restarting); e != nil {
			return nil, e
		}
		s.Profile = profile
		m := summary(s)
		m["restarting"] = restarting
		return m, nil
	case "geo":
		// New addresses count at once, but are only saved if they lead to rules.
		if o := &s.Profile.Settings; engine.Full {
			o.GeositeURL, o.GeoIPURL = req.Options.GeositeURL, req.Options.GeoIPURL
			if !o.Valid() {
				return nil, engine.ErrURL
			}
		}
		files, e := s.fetchGeo(pageLimit)
		if e == nil {
			e = s.updateGeo(files)
		}
		if e != nil {
			return nil, e
		}
	case "resetGeo":
		s.Geo, s.Profile.Settings.GeositeURL, s.Profile.Settings.GeoIPURL = "", "", ""
		if bad := s.badEntry(s.Profile.Settings); bad != "" {
			return nil, entryError{"geoEntry", bad}
		}
		if e = save(s); e != nil {
			return nil, e
		}
	case "dnsCheck":
		if text(runtimeDir+"/status") != "running" {
			return nil, errors.New("dnsFail")
		}
		result, err := testDNS()
		if err != nil {
			return nil, err
		}
		return M{"ms": result.MS, "address": result.Address, "count": result.Count}, nil
	case "check":
		if text(runtimeDir+"/status") != "running" {
			return nil, errors.New("check")
		}
		result, e := engine.Check("tcp4", "127.0.0.1:19533", 12*time.Second)
		if e != nil {
			return nil, e
		}
		return M{"ms": result.MS, "http": result.Status, "tls": result.TLS}, nil
	default:
		return nil, engine.ErrSettings
	}
	return summary(s), nil
}

// lock keeps two actions of the same kind from getting in each other's way.
func lock(name string) (unlock func(), err error) {
	f, err := fileLock(name)
	if err != nil {
		return nil, err
	}
	return func() { f.Close() }, nil
}

func fileLock(name string) (*os.File, error) {
	f, e := os.OpenFile(runtimeDir+"/"+name+".lock", os.O_CREATE|os.O_RDWR, 0600)
	if e != nil {
		return nil, errDisk
	}
	if syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		f.Close()
		return nil, errors.New("busy")
	}
	return f, nil
}

// health polls only the fields that can change while the page is idle.
// Keep subscription contents and node names out of this response.
func health() (M, error) {
	s, err := read()
	if err != nil {
		return nil, err
	}
	status := text(runtimeDir + "/status")
	if status == "" {
		status = "off"
	}
	standby := ""
	if status == "running" && s.onStandby() {
		standby = s.inUse().Node.ID
	}
	return M{"status": status, "selected": s.Profile.Settings.Selected, "standby": standby,
		"ipv6": ipv6State(), "lastSwitch": lastSwitch(), "version": version, "upgrade": upgradeStatus()}, nil
}

func rpc(method string) (M, error) {
	if method == "state" {
		return change(Request{Action: "state"})
	}
	if method != "action" {
		return nil, engine.ErrSettings
	}
	var input struct {
		Payload string `json:"payload"`
	}
	var req Request
	b, e := io.ReadAll(io.LimitReader(os.Stdin, 65537))
	if e != nil || len(b) > 65536 || json.Unmarshal(b, &input) != nil || json.Unmarshal([]byte(input.Payload), &req) != nil {
		return nil, engine.ErrSettings
	}
	if os.MkdirAll(runtimeDir, 0700) != nil {
		return nil, errDisk
	}
	if req.Action == "health" {
		return health()
	}
	if req.Action == "checkUpgrade" {
		return checkUpgrade()
	}
	if req.Action == "upgrade" {
		return startUpgrade(req.ID)
	}
	sweep()
	// A test changes nothing, so it may run beside another action. But each one takes
	// the memory of a second core, so never run two.
	name := "control"
	if req.Action == "try" {
		name = "test"
	}
	unlock, e := lock(name)
	if e != nil {
		return nil, e
	}
	defer unlock()
	if name == "control" {
		cleanupRestore()
	}
	switch req.Action {
	case "state", "stop", "report", "detail", "diagnostics", "backup", "subscription", "try", "check", "dnsCheck":
	default:
		if switchPending() {
			return nil, errors.New("busy")
		}
	}
	result, err := change(req)
	if req.Action != "backup" && req.Action != "restore" && req.Action != "diagnostics" && req.Action != "report" && req.Action != "detail" && req.Action != "subscription" && req.Action != "state" {
		record(req.Action, err)
	}
	return result, err
}

// render writes the Xray config. With tcpDNS the service has found that the node
// does not answer UDP DNS. That lasts until the next start and is not saved.
func render(lan string, tcpDNS bool) error {
	sweep()
	s, e := read()
	if e != nil {
		return e
	}
	// A probe can change the DNS families while a downloaded GEO update
	// is still waiting for Apply. Keep all active files and markers together.
	dnsOnly := os.Getenv("QLITE_DNS_ONLY") == "1"
	if dnsOnly {
		s.Geo, _, _ = strings.Cut(text(runtimeDir+"/geo"), ":")
	}
	s.Profile.Settings.DNSTCP = s.Profile.Settings.DNSTCP || tcpDNS
	c, e := engine.Config(s.forRender(), lan, s.servers(time.Now()), runtimeDir+"/relay")
	if e != nil {
		return e
	}
	// The service guards the listeners first. Without that, there must not be any.
	if dev, _, _ := strings.Cut(text(runtimeDir+"/lan6"), " "); dev != "" {
		engine.AddIPv6(c, s.Profile.Settings, dev, os.Getenv("QLITE_DNS6"))
	}
	engine.AddClientInbounds(c, s.Profile.Settings, strings.Fields(text(runtimeDir+"/devices")))
	if err := atomic(runtimeDir+"/clients", []byte(s.Profile.Settings.ClientRules())); err != nil {
		return err
	}
	failover := engine.Full && s.Profile.Settings.Failover
	if failover {
		// For replaceOutbounds. Only root can open the socket.
		engine.Switchable(c)
		c["api"] = M{"tag": "api", "listen": runtimeDir + "/api", "services": []string{"HandlerService", "RoutingService"}}
	}
	capacity := configureUDP(c)
	_ = atomic(runtimeDir+"/udp-capacity", []byte(fmt.Sprint(capacity)))
	b, e := json.Marshal(c)
	if e != nil || atomic(runtimeDir+"/config.json", b) != nil {
		return errDisk
	}
	asset := s.rules()
	o := s.Profile.Settings
	if !dnsOnly {
		if err := atomic(runtimeDir+"/geo", []byte(geoInfo(s).marker(s.Geo))); err != nil {
			return err
		}
		writeBypass(asset, o)
	}
	fmt.Printf("%s %t %s %d %s %t %s\n", asset, o.UDP, o.QUICRule(), o.Delay, o.ProxyDNS(), failover, o.IPv6)
	return nil
}
func main() {
	syscall.Umask(0077)
	_, profileErr := os.Stat("/usr/lib/q-lite/full")
	engine.Full = profileErr == nil
	if len(os.Args) == 2 && os.Args[1] == "lans" {
		s, err := read()
		if err != nil || !s.Profile.Settings.ValidPolicy() {
			os.Exit(1)
		}
		fmt.Println(strings.Join(s.Profile.Settings.Networks(), " "))
		return
	}
	if len(os.Args) == 2 && (os.Args[1] == "switch-done" || os.Args[1] == "switch-failed") {
		if switchFinished(os.Args[1] == "switch-done") != nil {
			os.Exit(1)
		}
		return
	}
	if len(os.Args) == 3 && os.Args[1] == "install-lock" {
		if err := lockedSetup(os.Args[2]); err != nil {
			os.Exit(1)
		}
		return
	}
	if len(os.Args) == 3 && os.Args[1] == "upgrade-worker" {
		runUpgrade(os.Args[2])
		return
	}
	if len(os.Args) >= 3 && os.Args[1] == "render" {
		if render(os.Args[2], len(os.Args) == 4 && os.Args[3] == "tcp") != nil {
			os.Exit(1)
		}
		return
	}
	if len(os.Args) == 2 && os.Args[1] == "watch" {
		if watch() != nil {
			os.Exit(1)
		}
		return
	}
	if len(os.Args) == 3 && os.Args[1] == "auto" {
		if auto(os.Args[2], time.Now()) != nil {
			os.Exit(1)
		}
		return
	}
	if len(os.Args) == 2 && os.Args[1] == "probe" {
		if !answersDNS() {
			os.Exit(1)
		}
		return
	}
	if len(os.Args) == 2 && os.Args[1] == "probe6" {
		if !answersIPv6() {
			os.Exit(1)
		}
		return
	}
	if len(os.Args) == 2 && os.Args[1] == "follow6" {
		followIPv6()
		return
	}
	if len(os.Args) != 2 {
		os.Exit(2)
	}
	reply, e := rpc(os.Args[1])
	if e != nil {
		reply = M{"error": e.Error()}
		if bad, ok := e.(entryError); ok {
			reply["value"] = bad.value
		}
		if none, ok := e.(engine.NoNodes); ok {
			reply["skipped"] = none.Skipped
		}
	}
	json.NewEncoder(os.Stdout).Encode(reply)
}
