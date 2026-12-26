package main

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"qlite/internal/engine"
)

var lookupHost = func(ctx context.Context, host string) (out []string) {
	ips, _ := net.DefaultResolver.LookupNetIP(ctx, "ip4", host)
	for _, ip := range ips {
		out = append(out, ip.Unmap().String())
	}
	return out
}

// address is what a lookup found, with its time.
type address struct {
	IPs []string
	At  int64
}

// Subscriptions often carry nodes that only show a text, and give them the address
// of something well known. That must not take a resolver or a site off the proxy.
var resolvers = strings.Fields("1.1.1.1 1.0.0.1 8.8.8.8 8.8.4.4 9.9.9.9 149.112.112.112 208.67.222.222 208.67.220.220 223.5.5.5 223.6.6.6 119.29.29.29 114.114.114.114")

// The short rules lack the first two categories, the full ones lack the third.
var abroad = strings.Fields("geolocation-!cn gfw proxy google youtube github cloudflare telegram twitter netflix openai microsoft apple")

const maxAddresses = 8

// servers returns where all nodes listen. Names are looked up once for as long as
// the service runs. If an address changes later, devices with a proxy of their own
// only take the longer way again.
func (s State) servers(now time.Time) engine.Servers {
	known := map[string]address{}
	path := runtimeDir + "/servers.json"
	raw, _ := os.ReadFile(path)
	_ = json.Unmarshal(raw, &known)
	// Sites with the same address as a node would go around the proxy, too.
	nodes := slices.DeleteFunc(append(s.all(), s.Profile.Node), engine.Node.Shared)
	var names, missing []string
	for _, n := range nodes {
		if _, err := netip.ParseAddr(n.Host); err != nil && n.Host != "" && !slices.Contains(names, n.Host) {
			names = append(names, n.Host)
		}
	}
	if len(names) > 0 {
		geosite, _ := os.ReadFile(s.rules() + "/geosite.dat")
		sites := engine.Listed(geosite, names, abroad)
		names = slices.DeleteFunc(names, func(name string) bool { return sites[name] })
	}
	for _, name := range names {
		// A name without an address gets another chance, but not at once.
		if a, ok := known[name]; !ok || (len(a.IPs) == 0 && now.Unix()-a.At >= 60) {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		answers, slots := make([][]string, len(missing)), make(chan bool, 64)
		var wait sync.WaitGroup
		for i, name := range missing {
			wait.Add(1)
			go func() {
				defer wait.Done()
				slots <- true
				each, stop := context.WithTimeout(ctx, time.Second)
				answers[i] = lookupHost(each, name)
				stop()
				<-slots
			}()
		}
		wait.Wait()
		for i, name := range missing {
			known[name] = address{answers[i][:min(len(answers[i]), maxAddresses)], now.Unix()}
		}
		if b, err := json.Marshal(known); err == nil {
			_ = atomic(path, b)
		}
	}
	o, found := s.Profile.Settings, engine.Servers{Ports: map[int][]string{}, Names: names}
	for _, n := range nodes {
		ips := []string{n.Host}
		if slices.Contains(names, n.Host) {
			ips = known[n.Host].IPs
		}
		for _, ip := range ips {
			a, err := netip.ParseAddr(ip)
			if err != nil || !a.Is4() || !a.IsGlobalUnicast() || a.IsPrivate() || ip == o.Local || ip == o.Remote || slices.Contains(resolvers, ip) || slices.Contains(found.Ports[n.Port], ip) {
				continue
			}
			found.Ports[n.Port] = append(found.Ports[n.Port], ip)
		}
	}
	return found
}

// route tells how to fetch updates. The page gives up after about 20 seconds.
func (s State) route(limit time.Duration) engine.Route {
	r := engine.Route{Mode: s.Profile.Settings.Fetch, Limit: limit}
	if text(runtimeDir+"/status") == "running" {
		if _, err := os.Stat(runtimeDir + "/relay"); err == nil {
			r.Socket = runtimeDir + "/relay"
		}
	}
	return r
}

const pageLimit = 17 * time.Second

var downloadGeo = engine.Geo

// fetchGeo gets the rule files. It changes nothing, so it needs no lock.
func (s State) fetchGeo(limit time.Duration) (map[string][]byte, error) {
	o := s.Profile.Settings
	return downloadGeo(s.route(limit), o.GeoIPURL, o.GeositeURL)
}

// updateGeo saves the rule files for the next start of the core.
func (s *State) updateGeo(files map[string][]byte) error {
	// Xray does not start with a category that the rules lack.
	if bad := s.Profile.Settings.BadEntry(func(name string) ([]byte, error) { return files[name], nil }); bad != "" {
		return entryError{"geoEntry", bad}
	}
	return storeGeo(s, files)
}

func storeGeo(s *State, files map[string][]byte) error {
	meta, old := newGeoInfo(files), geoInfo(*s)
	for _, uri := range []string{s.Profile.Settings.GeositeURL, s.Profile.Settings.GeoIPURL} {
		if u, err := url.Parse(uri); err == nil && u.Hostname() != "" && !strings.Contains(meta.From, u.Hostname()) {
			meta.From = strings.TrimPrefix(meta.From+", "+u.Hostname(), ", ")
		}
	}
	if s.Geo != "" && old.GeoIP == meta.GeoIP && old.Geosite == meta.Geosite {
		// Nothing new, so nothing to load again. Only the date changes.
		if err := meta.save(s.rules()); err != nil {
			return err
		}
		return save(*s)
	}
	slot := "a"
	if s.Geo == "a" {
		slot = "b"
	}
	dir := home + "/geo-" + slot
	if os.MkdirAll(dir, 0700) != nil {
		return errDisk
	}
	for _, name := range []string{"geosite.dat", "geoip.dat"} {
		if atomic(dir+"/"+name, files[name]) != nil {
			return errDisk
		}
	}
	// Files of the user may be large, and the core needs memory of its own to read them.
	clear(files)
	debug.FreeOSMemory()
	if meta.From != "" && !loads(dir, s.Profile.Settings) {
		return errors.New("geo")
	}
	if err := meta.save(dir); err != nil {
		return err
	}
	s.Geo = slot
	return save(*s)
}

// loads lets the core read rules of unknown origin before anything depends on them.
var loads = func(dir string, o engine.Settings) bool {
	return accepts(dir, dir, engine.RulesConfig(o))
}

// starts is false if the core refuses the node, whether or not it answers.
var starts = func(n engine.Node) bool {
	return accepts(runtimeDir, bundle, engine.ProbeConfig([]engine.Node{n}, runtimeDir))
}

func accepts(dir, assets string, cfg M) bool {
	b, err := json.Marshal(cfg)
	config, e := filepath.Abs(dir + "/test.json")
	if err != nil || e != nil || atomic(config, b) != nil {
		return false
	}
	defer os.Remove(config)
	c := exec.Command(bundle+"/xray", "run", "-test", "-config", config)
	c.Env = append(os.Environ(), "XRAY_LOCATION_ASSET="+assets)
	endWithParent(c)
	return c.Run() == nil
}

// A subscription may reuse the same label for several connection types.
// Credentials and endpoints can rotate without changing the type.
func sameNodeType(a, b engine.Node) bool {
	return a.Kind == b.Kind && a.Security == b.Security && a.Flow == b.Flow &&
		a.Transport == b.Transport && a.Cipher == b.Cipher &&
		(a.Encryption == "") == (b.Encryption == "")
}

// follow moves the profile to the node that took the place of the one in use, which
// is the only one of its name and kind after an update of the subscription. Nothing
// shows that another protocol works here, or TLS in place of REALITY. The user decides.
func (s *State) follow(g Subscription) bool {
	old, next := s.Profile.Node, engine.Node{}
	if !engine.Full || !strings.HasPrefix(old.ID, g.ID+":") {
		return false
	}
	for _, n := range g.Nodes {
		if n.ID == old.ID {
			s.Profile.Node.Name = n.Name
			return false
		}
		if n.Name == old.Name && sameNodeType(n, old) {
			if next.ID != "" {
				return false
			}
			next = n
		}
	}
	if next.ID == "" {
		return false
	}
	if !starts(next) {
		// The service would stop with it.
		return false
	}
	s.Profile.Node, s.Profile.Settings.Selected = next, next.ID
	return true
}

// A background update is not a request to switch nodes. Keep the standby and
// its recovery counters, including when rules and subscriptions update together.
func reload() error {
	if takesOver() {
		if err := relaunch(); err == nil || readStandby().Node.ID != "" {
			// A full restart would discard the live standby.
			return err
		}
	}
	return initAction("restart")
}

// due is true if the time for an update has passed since the last one. The zone is
// the offset of the router's local time, because Go does not read /etc/TZ.
func due(updated int64, days, hour, offset int, now time.Time) bool {
	if days <= 0 {
		return false
	}
	here := now.In(time.FixedZone("", offset))
	slot := time.Date(here.Year(), here.Month(), here.Day(), hour, 0, 0, 0, here.Location())
	if slot.After(here) {
		slot = slot.AddDate(0, 0, -1)
	}
	return time.Unix(updated, 0).Before(slot.AddDate(0, 0, 1-days))
}

func zoneOffset(zone string) int {
	n, err := strconv.Atoi(zone)
	if err != nil || len(zone) != 5 {
		return 0
	}
	return (n/100*60 + n%100) * 60
}

// lockSoon waits for an action of the page to end.
func lockSoon() (unlock func(), err error) {
	for range 40 {
		if unlock, err = lock("control"); err == nil {
			return unlock, nil
		}
		time.Sleep(lockPause)
	}
	return nil, err
}

var lockPause = time.Second

// auto updates what is due. The service calls it every five minutes. After a failure
// it waits for an hour, because sources limit how often they answer, and for a day if
// the rules that it got are of no use. Downloads run without the lock, so that the
// page and failover never wait for them.
func auto(zone string, now time.Time) error {
	s, err := read()
	if err != nil || !engine.Full || text(runtimeDir+"/status") != "running" {
		return err
	}
	since := func(name string) int64 {
		at, _ := strconv.ParseInt(text(runtimeDir+"/"+name), 10, 64)
		return now.Unix() - at
	}
	mark := func(name string) error { return atomic(runtimeDir+"/"+name, []byte(strconv.FormatInt(now.Unix(), 10))) }
	o, offset := s.Profile.Settings, zoneOffset(zone)
	var groups []Subscription
	for _, g := range s.Groups {
		if due(g.Updated, o.NodesEvery, o.Hour, offset, now) {
			groups = append(groups, g)
		}
	}
	rules := due(geoInfo(s).Updated, o.GeoEvery, o.Hour, offset, now) && since("refused") >= 86400
	if (len(groups) == 0 && !rules) || since("tried") < 3600 {
		return nil
	}
	if err = mark("tried"); err != nil {
		return err
	}
	pid, again := text(runtimeDir+"/pid"), false
	// keep saves a download, unless what it belongs to is gone.
	keep := func(event string, err error, fn func(s *State) (bool, error)) error {
		unlock, e := lockSoon()
		if e != nil {
			return e
		}
		defer unlock()
		now, e := read()
		if e != nil || text(runtimeDir+"/pid") != pid || switchPending() {
			return errors.New("service")
		}
		changed := false
		if err == nil {
			changed, err = fn(&now)
		}
		record(event, err)
		again = again || changed
		return nil
	}
	for _, g := range groups {
		data, err := fetchSubscription(s.route(time.Minute), g.URL, engine.MaxBytes)
		if e := keep("autoNodes", err, func(s *State) (bool, error) {
			if now := s.group(g.ID); now == nil || now.URL != g.URL {
				return false, errGroup
			}
			moved, _, _, err := s.storeGroup(g.ID, data)
			return moved && !s.onStandby(), err
		}); e != nil {
			return e
		}
	}
	if rules {
		files, err := s.fetchGeo(2 * time.Minute)
		if e := keep("autoGeo", err, func(s *State) (bool, error) {
			if s.Profile.Settings.GeositeURL != o.GeositeURL || s.Profile.Settings.GeoIPURL != o.GeoIPURL {
				return false, engine.ErrURL
			}
			before := geoInfo(*s).marker(s.Geo)
			if err := s.updateGeo(files); err != nil {
				_ = mark("refused")
				return false, err
			}
			return geoInfo(*s).marker(s.Geo) != before, nil
		}); e != nil {
			return e
		}
	}
	if !again {
		return nil
	}
	unlock, err := lockSoon()
	if err != nil {
		return err
	}
	defer unlock()
	if text(runtimeDir+"/pid") != pid || !active() {
		return nil
	}
	return reload()
}
