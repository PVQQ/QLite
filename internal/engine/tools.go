package engine

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"time"
)

type GoogleResult struct {
	MS     int64
	Status int
	TLS    string
}

// Check opens a page of Google through a listener that leads there by way of a node.
func Check(network, address string, limit time.Duration) (GoogleResult, error) {
	client := http.Client{Timeout: limit, Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, address)
		},
	}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	start := time.Now()
	r, err := client.Get("https://www.google.com/generate_204")
	if err != nil {
		return GoogleResult{}, errors.New("check")
	}
	defer r.Body.Close()
	if r.StatusCode != 204 || r.TLS == nil {
		return GoogleResult{}, errors.New("check")
	}
	return GoogleResult{MS: time.Since(start).Milliseconds(), Status: r.StatusCode, TLS: tls.VersionName(r.TLS.Version)}, nil
}

type asset struct {
	name string
	data []byte
	err  error
}

// geoFiles returns the names of the rule files at their source. The full list of
// domains takes 5 MB more memory than the short one. The full list of addresses
// has 17 MB, and all it adds are countries other than China.
func geoFiles() (geoip, geosite string) {
	if Full {
		return "geoip-lite.dat", "geosite.dat"
	}
	return "geoip-lite.dat", "geosite-lite.dat"
}

// geoLimit is for files from an address of the user. The largest common one has 20 MB.
const geoLimit = 32 << 20

// Geo fetches the rule files. An address that is empty stands for the usual source,
// which publishes checksums. Files from elsewhere only have to contain what the
// service itself needs.
func Geo(route Route, geoipURL, geositeURL string) (map[string][]byte, error) {
	const base = "https://github.com/MetaCubeX/meta-rules-dat/releases/download/latest/"
	geoip, geosite := geoFiles()
	type source struct {
		uri   string
		limit int64
	}
	sources := map[string]source{}
	for name, f := range map[string]struct {
		own, usual string
		limit      int64
	}{"geoip.dat": {geoipURL, geoip, 1 << 20}, "geosite.dat": {geositeURL, geosite, 8 << 20}} {
		if f.own != "" {
			sources[name] = source{f.own, geoLimit}
		} else {
			sources[name], sources[name+".sum"] = source{base + f.usual, f.limit}, source{base + f.usual + ".sha256sum", 512}
		}
	}
	ch := make(chan asset, len(sources))
	for name, f := range sources {
		go func() {
			data, err := route.Get(f.uri, f.limit)
			ch <- asset{name, data, err}
		}()
	}
	files := map[string][]byte{}
	for range sources {
		f := <-ch
		if f.err != nil {
			return nil, f.err
		}
		files[f.name] = f.data
	}
	for name, need := range map[string][]string{"geoip.dat": {"cn", "private"}, "geosite.dat": {"cn"}} {
		if _, ok := sources[name+".sum"]; ok {
			sum := strings.Fields(string(files[name+".sum"]))
			if len(sum) == 0 || sum[0] != fmt.Sprintf("%x", sha256.Sum256(files[name])) {
				return nil, errors.New("geo")
			}
			delete(files, name+".sum")
		}
		known := categories(files[name])
		for _, v := range need {
			if !known[v] {
				return nil, errors.New("geo")
			}
		}
	}
	return files, nil
}

// Count returns the number of categories in a rule file.
func Count(file []byte) int { return len(categories(file)) }
