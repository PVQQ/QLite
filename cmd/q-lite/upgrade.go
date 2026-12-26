package main

import (
	"crypto/sha256"
	"errors"
	"fmt"
	goversion "go/version"
	"io"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"syscall"
	"time"
)

// Set at build time. The shell also checks the router ABI before staging.
var platform string

const (
	pinSource = "https://raw.githubusercontent.com/PVQQ/QLite/main/install.sh"
	releases  = "https://github.com/PVQQ/QLite/releases/download/v"
	upgrader  = "/usr/lib/q-lite/upgrade.sh"
	maxBundle = 17 << 20
)

var stable = regexp.MustCompile(`^(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})$`)
var errCheck = errors.New("upgradeCheckFailed")

type releasePin struct {
	tag, url, digest string
}

// Treat the published installer as data only. Accept exactly one canonical
// pin for this build, never a URL supplied by the browser.
func parsePin(data []byte, arch string) (releasePin, error) {
	switch arch {
	case "arm32", "arm64", "mips", "mipsel":
	default:
		return releasePin{}, errCheck
	}
	pattern := `(?m)^        ` + arch + `\) url='` + regexp.QuoteMeta(releases) +
		`([0-9.]+)/q-lite-` + arch + `\.tgz'\n            sha='([a-f0-9]{64})' ;;$`
	m := regexp.MustCompile(pattern).FindAllSubmatch(data, 2)
	if len(m) != 1 || !stable.Match(m[0][1]) {
		return releasePin{}, errCheck
	}
	tag := string(m[0][1])
	return releasePin{tag, releases + tag + "/q-lite-" + arch + ".tgz", string(m[0][2])}, nil
}

func newer(tag, current string) bool {
	return stable.MatchString(tag) && stable.MatchString(current) &&
		goversion.Compare("go"+tag, "go"+current) > 0
}

func redirectRelease(r *http.Request, via []*http.Request) error {
	if len(via) > 4 || r.URL.Scheme != "https" || r.URL.User != nil ||
		(r.URL.Host != "release-assets.githubusercontent.com" && r.URL.Host != "objects.githubusercontent.com") {
		return errCheck
	}
	return nil
}

func fetchPin() (releasePin, error) {
	client := http.Client{Timeout: 12 * time.Second, CheckRedirect: redirectRelease}
	resp, err := client.Get(pinSource)
	if err != nil {
		return releasePin{}, errCheck
	}
	defer resp.Body.Close()
	const limit = 128 << 10
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil || resp.StatusCode != http.StatusOK || len(data) > limit {
		return releasePin{}, errCheck
	}
	return parsePin(data, platform)
}

func checkUpgrade() (M, error) {
	pin, err := fetchPin()
	if err != nil || !stable.MatchString(version) {
		return nil, errCheck
	}
	return M{"latest": pin.tag, "available": newer(pin.tag, version)}, nil
}

func copyBundle(dst io.Writer, src io.Reader, digest string) error {
	sum := sha256.New()
	n, err := io.Copy(io.MultiWriter(dst, sum), io.LimitReader(src, maxBundle+1))
	if err != nil || n == 0 || n > maxBundle || fmt.Sprintf("%x", sum.Sum(nil)) != digest {
		return errors.New("upgradeVerify")
	}
	return nil
}

func downloadBundle(path string, pin releasePin) error {
	client := http.Client{Timeout: 8 * time.Minute, CheckRedirect: redirectRelease}
	resp, err := client.Get(pin.url)
	if err != nil {
		return errCheck
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.ContentLength > maxBundle {
		return errCheck
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return errDisk
	}
	err = copyBundle(f, resp.Body, pin.digest)
	if closeErr := f.Close(); closeErr != nil {
		return errDisk
	}
	return err
}

func progress(key string) error {
	return atomic(runtimeDir+"/upgrade", []byte(key))
}

func upgradeStatus() string {
	key := text(runtimeDir + "/upgrade")
	if key == "upgradeDownload" || key == "upgradeInstall" {
		// A killed worker cannot leave the page permanently locked.
		if unlock, err := lock("upgrade"); err == nil {
			defer unlock()
			key = text(runtimeDir + "/upgrade")
			if key == "upgradeDownload" || key == "upgradeInstall" {
				return "upgradeFailed"
			}
		}
	}
	return key
}

// The web worker already holds these locks. A manual upgrade takes the
// same locks using the verified new binary, including on a first install.
func lockedSetup(path string) error {
	if err := os.MkdirAll(runtimeDir, 0700); err != nil {
		fmt.Println("Q ERROR setup")
		return err
	}
	for _, name := range []string{"control", "test", "upgrade"} {
		unlock, err := lock(name)
		if err != nil {
			fmt.Println("Q ERROR busy")
			return err
		}
		defer unlock()
	}
	if switchPending() {
		fmt.Println("Q ERROR busy")
		return errors.New("busy")
	}
	cmd := exec.Command("sh", path, "locked")
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	return cmd.Run()
}

func startUpgrade(tag string) (M, error) {
	if !newer(tag, version) {
		return nil, errCheck
	}
	// Pass the open descriptions to the detached worker. No gap between
	// accepting the request and excluding other writes and node tests.
	cmd := exec.Command("/usr/lib/q-lite/control", "upgrade-worker", tag)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	for _, name := range []string{"control", "test", "upgrade"} {
		f, err := fileLock(name)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		cmd.ExtraFiles = append(cmd.ExtraFiles, f)
	}
	if switchPending() {
		return nil, errors.New("busy")
	}
	if _, err := read(); err != nil {
		return nil, err
	}
	if err := progress("upgradeDownload"); err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		_ = progress("upgradeFailed")
		return nil, errDisk
	}
	_ = cmd.Process.Release()
	return M{"upgrade": "upgradeDownload"}, nil
}

func setupFailure(out []byte) string {
	for _, key := range []string{"flash", "ram", "tmp"} {
		if strings.Contains(string(out), "Q ERROR "+key) {
			return "upgradeSpace"
		}
	}
	if strings.Contains(string(out), "Q RESTORED") {
		return "upgradeRestored"
	}
	return "upgradeFailed"
}

func runUpgrade(tag string) {
	for fd := 3; fd <= 5; fd++ {
		syscall.CloseOnExec(fd)
	}
	result := "upgradeFailed"
	defer func() { _ = progress(result) }()
	// Confirm the requested version again in case main changed after checking.
	pin, err := fetchPin()
	if err != nil || pin.tag != tag || !newer(tag, version) {
		result = "upgradeCheckFailed"
		return
	}
	if out, err := exec.Command("sh", upgrader, "check", platform).Output(); err != nil {
		result = setupFailure(out)
		return
	}
	dir, err := os.MkdirTemp("/tmp", "q-upgrade-")
	if err != nil {
		result = "upgradeSpace"
		return
	}
	defer os.RemoveAll(dir)
	path := dir + "/app.tgz"
	if err = downloadBundle(path, pin); err != nil {
		result = err.Error()
		return
	}
	if progress("upgradeInstall") != nil {
		return
	}
	out, err := exec.Command("sh", upgrader, "install", platform, path, tag).Output()
	if err != nil {
		result = setupFailure(out)
		return
	}
	result = "upgradeDone"
}
