package main

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"qlite/internal/engine"
)

const testLimit = 6 * time.Second

var errCore = errors.New("core")

// sweep removes what a test left behind that was ended from outside. No test takes
// a minute.
func sweep() {
	left, _ := filepath.Glob(runtimeDir + "/test-*")
	for _, dir := range left {
		if info, err := os.Stat(dir); err == nil && info.IsDir() && time.Since(info.ModTime()) > time.Minute {
			os.RemoveAll(dir)
		}
	}
}

// secondCore runs Xray with another config for a moment. The running one, if any,
// does not notice. The config listens on the named sockets in dir.
func secondCore(sockets []string, build func(dir string) M, use func(dir string)) error {
	dir, err := os.MkdirTemp(runtimeDir, "test-")
	if err != nil {
		return errDisk
	}
	defer os.RemoveAll(dir)
	b, err := json.Marshal(build(dir))
	if err != nil || os.WriteFile(dir+"/config.json", b, 0600) != nil {
		return errDisk
	}
	c := exec.Command(bundle+"/xray", "run", "-config", dir+"/config.json")
	endWithParent(c)
	if c.Start() != nil {
		return errCore
	}
	done := make(chan struct{})
	go func() { c.Wait(); close(done) }()
	defer func() { c.Process.Kill(); <-done }()
	// Xray opens them in no particular order.
	missing := func() bool {
		for _, name := range sockets {
			if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
				return true
			}
		}
		return false
	}
	for deadline := time.Now().Add(10 * time.Second); missing(); {
		select {
		case <-done:
			return errCore
		case <-time.After(20 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			return errCore
		}
	}
	// A file appears a moment before its socket listens.
	time.Sleep(20 * time.Millisecond)
	use(dir)
	return nil
}

// testNodes opens a page through each node at the same time. It returns the
// milliseconds that took, or 0 for a node that failed.
var testNodes = func(nodes []engine.Node) ([]int64, error) {
	ms, sockets := make([]int64, len(nodes)), make([]string, len(nodes))
	for i := range nodes {
		sockets[i] = strconv.Itoa(i)
	}
	err := secondCore(sockets, func(dir string) M { return engine.ProbeConfig(nodes, dir) }, func(dir string) {
		var wait sync.WaitGroup
		for i := range nodes {
			wait.Add(1)
			go func() {
				defer wait.Done()
				if r, err := engine.Check("unix", dir+"/"+sockets[i], testLimit); err == nil {
					ms[i] = max(r.MS, 1)
				}
			}()
		}
		wait.Wait()
	})
	return ms, err
}
