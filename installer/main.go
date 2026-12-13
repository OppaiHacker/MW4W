// MW4W-Setup.exe: the whole repo (install.ps1, uninstall.ps1, pack/, wallpapers/)
// in one file. It unpacks itself to %TEMP% and runs install.ps1, or uninstall.ps1
// with --uninstall. Other arguments go to the script (-NoStart, -KeepWallpaper).
// --repair reinstalls everything (dependencies, every pack file) and keeps the
// user's settings and wallpaper; --update installs the latest GitHub release.
// Started with no arguments on a PC that has MW4W, it asks which of these to do.
// Build: build.sh (copies the payload next to this file, then go build).
package main

import (
	"embed"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

//go:embed all:payload
var payload embed.FS

var version = "dev"

func main() {
	fmt.Printf("MW4W %s - ML4W-style Hyprland on Windows (GlazeWM + Zebar)\n\n", version)
	code := run(os.Args[1:])
	if !quiet(os.Args[1:]) {
		fmt.Print("\nPress Enter to close...")
		fmt.Scanln()
	}
	os.Exit(code)
}

func quiet(args []string) bool {
	for _, a := range args {
		if strings.EqualFold(a, "--quiet") || strings.EqualFold(a, "/quiet") {
			return true
		}
	}
	return false
}

const latestAPI = "https://api.github.com/repos/OppaiHacker/MW4W/releases/latest"

func run(args []string) int {
	script := "install.ps1"
	var pass []string
	mode := ""
	for _, a := range args {
		switch strings.ToLower(strings.TrimLeft(a, "-/")) {
		case "uninstall":
			mode = "uninstall"
		case "repair":
			mode = "repair"
		case "update":
			mode = "update"
		case "quiet":
		case "help", "?", "h":
			fmt.Println("Usage: MW4W-Setup.exe [-NoStart] [-KeepWallpaper] [-ReplaceExplorer] [--update | --repair | --uninstall] [--quiet]")
			return 0
		default:
			pass = append(pass, a)
		}
	}
	if mode == "" && len(args) == 0 {
		if v := installed(); v != "" {
			mode = menu(v)
		}
	}
	switch mode {
	case "cancel":
		return 0
	case "uninstall":
		script = "uninstall.ps1"
	case "repair":
		pass = append(pass, "-Repair", "-KeepWallpaper")
	case "update":
		if code, done := update(pass); done {
			return code
		}
		pass = append(pass, "-KeepWallpaper")
	}

	dir, err := os.MkdirTemp("", "mw4w-setup-")
	if err != nil {
		fmt.Println("error:", err)
		return 1
	}
	defer os.RemoveAll(dir)
	if err := unpack(dir); err != nil {
		fmt.Println("error unpacking:", err)
		return 1
	}

	cmd := exec.Command("powershell", append([]string{"-NoProfile", "-ExecutionPolicy", "Bypass", "-File", filepath.Join(dir, script)}, pass...)...)
	cmd.Dir = dir
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		fmt.Println("\nMW4W setup failed:", err)
		return 1
	}
	return 0
}

// installed returns the installed MW4W version: "" when MW4W is not installed,
// "?" for an install older than 1.3.9 (it wrote no VERSION file).
func installed() string {
	pack := filepath.Join(os.Getenv("USERPROFILE"), ".glzr", "zebar", "mw4w")
	if b, err := os.ReadFile(filepath.Join(pack, "VERSION")); err == nil {
		return strings.TrimSpace(string(b))
	}
	if _, err := os.Stat(filepath.Join(pack, "bar.html")); err == nil {
		return "?"
	}
	return ""
}

func menu(v string) string {
	fmt.Printf("MW4W %s is installed.\n\n  1  Update to the latest release\n  2  Repair (reinstall everything, keep settings)\n  3  Reinstall this version (%s)\n  4  Uninstall\n  0  Cancel\n\nChoice [1]: ", v, version)
	var c string
	fmt.Scanln(&c)
	fmt.Println()
	switch strings.TrimSpace(c) {
	case "", "1":
		return "update"
	case "2":
		return "repair"
	case "3":
		return "install"
	case "4":
		return "uninstall"
	}
	return "cancel"
}

// update installs the latest release. done=false: this exe is that release, so the
// caller installs its own payload (keeping the wallpaper).
func update(pass []string) (code int, done bool) {
	fmt.Println("Checking for the latest MW4W release...")
	tag, url, err := latest()
	if err != nil {
		fmt.Println("update check failed:", err)
		return 1, true
	}
	cur := installed()
	fmt.Printf("    installed %s, latest %s, this setup %s\n", cur, tag, version)
	if cur != "?" && cur != "" && !newer(tag, cur) {
		fmt.Println("MW4W is up to date. (--repair reinstalls it.)")
		return 0, true
	}
	if !newer(tag, version) {
		return 0, false
	}
	exe := filepath.Join(os.TempDir(), "MW4W-Setup-"+strings.TrimPrefix(tag, "v")+".exe")
	fmt.Println("Downloading", url)
	if err := download(url, exe); err != nil {
		fmt.Println("download failed:", err)
		return 1, true
	}
	cmd := exec.Command(exe, append(pass, "--update", "--quiet")...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		fmt.Println("\nMW4W update failed:", err)
		return 1, true
	}
	os.Remove(exe)
	return 0, true
}

func latest() (tag, url string, err error) {
	c := http.Client{Timeout: 30 * time.Second}
	r, err := c.Get(latestAPI)
	if err != nil {
		return "", "", err
	}
	defer r.Body.Close()
	if r.StatusCode != 200 {
		return "", "", fmt.Errorf("GitHub: %s", r.Status)
	}
	var rel struct {
		Tag    string `json:"tag_name"`
		Assets []struct {
			Name string `json:"name"`
			URL  string `json:"browser_download_url"`
		} `json:"assets"`
	}
	if err := json.NewDecoder(r.Body).Decode(&rel); err != nil {
		return "", "", err
	}
	for _, a := range rel.Assets {
		if strings.EqualFold(a.Name, "MW4W-Setup.exe") {
			return rel.Tag, a.URL, nil
		}
	}
	return "", "", fmt.Errorf("release %s has no MW4W-Setup.exe", rel.Tag)
}

func download(url, dst string) error {
	c := http.Client{Timeout: 10 * time.Minute}
	r, err := c.Get(url)
	if err != nil {
		return err
	}
	defer r.Body.Close()
	if r.StatusCode != 200 {
		return fmt.Errorf("%s", r.Status)
	}
	f, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err = io.Copy(f, r.Body); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// newer reports whether version a is above b ("v1.3.10" > "1.3.9"). Unparsable
// parts (a "dev" build) count as 0.
func newer(a, b string) bool {
	pa, pb := strings.Split(strings.TrimPrefix(a, "v"), "."), strings.Split(strings.TrimPrefix(b, "v"), ".")
	for i := 0; i < len(pa) || i < len(pb); i++ {
		var x, y int
		if i < len(pa) {
			x, _ = strconv.Atoi(pa[i])
		}
		if i < len(pb) {
			y, _ = strconv.Atoi(pb[i])
		}
		if x != y {
			return x > y
		}
	}
	return false
}

func unpack(dir string) error {
	root, err := fs.Sub(payload, "payload")
	if err != nil {
		return err
	}
	return fs.WalkDir(root, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		dst := filepath.Join(dir, filepath.FromSlash(p))
		if d.IsDir() {
			return os.MkdirAll(dst, 0o755)
		}
		b, err := fs.ReadFile(root, p)
		if err != nil {
			return err
		}
		return os.WriteFile(dst, b, 0o644)
	})
}
