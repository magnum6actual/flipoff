// Package service installs flipboardd to start automatically: a launchd job on
// macOS (a LaunchDaemon that starts at boot, before anyone logs in, like
// Plex's "start at boot" option) or a systemd unit on Linux.
package service

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"strings"
	"text/template"
)

// Label is the launchd label / systemd unit name.
const Label = "io.cardboardbox.flipboardd"

// Options describe the installed service.
type Options struct {
	Binary  string   // absolute path of the flipboardd binary
	Args    []string // arguments after "serve"
	User    string   // account to run as
	Home    string   // that account's home directory
	LogDir  string
	PerUser bool // macOS only: LaunchAgent (starts at login) instead of LaunchDaemon (starts at boot)
}

// Defaults works out who the service should run as. Under sudo that is the
// invoking user, so data lives in their home directory, not root's.
func Defaults() (Options, error) {
	bin, err := os.Executable()
	if err != nil {
		return Options{}, err
	}
	bin, _ = filepath.EvalSymlinks(bin)
	u, err := user.Current()
	if err != nil {
		return Options{}, err
	}
	if su := os.Getenv("SUDO_USER"); su != "" && u.Uid == "0" {
		if lu, err := user.Lookup(su); err == nil {
			u = lu
		}
	}
	o := Options{Binary: bin, User: u.Username, Home: u.HomeDir}
	if runtime.GOOS == "darwin" {
		o.LogDir = filepath.Join(u.HomeDir, "Library", "Logs", "Flipboard")
	}
	return o, nil
}

var plistTmpl = template.Must(template.New("plist").Funcs(template.FuncMap{"x": xmlEscape}).Parse(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key>
  <string>{{.Label}}</string>
  <key>ProgramArguments</key>
  <array>
    <string>{{x .Binary}}</string>
    <string>serve</string>
{{- range .Args}}
    <string>{{x .}}</string>
{{- end}}
  </array>
{{- if not .PerUser}}
  <key>UserName</key>
  <string>{{x .User}}</string>
{{- end}}
  <key>EnvironmentVariables</key>
  <dict>
    <key>HOME</key>
    <string>{{x .Home}}</string>
  </dict>
  <key>RunAtLoad</key>
  <true/>
  <key>KeepAlive</key>
  <true/>
  <key>ThrottleInterval</key>
  <integer>5</integer>
  <key>ProcessType</key>
  <string>Background</string>
  <key>StandardOutPath</key>
  <string>{{x .LogDir}}/flipboardd.log</string>
  <key>StandardErrorPath</key>
  <string>{{x .LogDir}}/flipboardd.log</string>
</dict>
</plist>
`))

var unitTmpl = template.Must(template.New("unit").Parse(`[Unit]
Description=Flipboard split-flap server
After=network-online.target
Wants=network-online.target

[Service]
User={{.User}}
Environment=HOME={{.Home}}
ExecStart={{.Binary}} serve{{range .Args}} {{.}}{{end}}
Restart=always
RestartSec=5

[Install]
WantedBy=multi-user.target
`))

func xmlEscape(s string) string {
	var b bytes.Buffer
	_ = xmlEscapeTo(&b, s)
	return b.String()
}

func xmlEscapeTo(b *bytes.Buffer, s string) error {
	r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&apos;")
	_, err := b.WriteString(r.Replace(s))
	return err
}

// Render returns the service file contents for this OS.
func Render(o Options) (string, error) { return render(o, runtime.GOOS) }

func render(o Options, goos string) (string, error) {
	var b bytes.Buffer
	data := struct {
		Options
		Label string
	}{o, Label}
	var err error
	if goos == "darwin" {
		err = plistTmpl.Execute(&b, data)
	} else {
		for _, a := range o.Args {
			if strings.ContainsAny(a, " \t\"'\\") {
				return "", fmt.Errorf("argument %q needs quoting; use a path without spaces", a)
			}
		}
		err = unitTmpl.Execute(&b, data)
	}
	return b.String(), err
}

// Path is where the service file is installed.
func Path(o Options) string {
	switch {
	case runtime.GOOS == "darwin" && o.PerUser:
		return filepath.Join(o.Home, "Library", "LaunchAgents", Label+".plist")
	case runtime.GOOS == "darwin":
		return "/Library/LaunchDaemons/" + Label + ".plist"
	default:
		return "/etc/systemd/system/flipboardd.service"
	}
}

// Install writes the service file and starts the service.
func Install(o Options) error {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		return fmt.Errorf("automatic start is not supported on %s", runtime.GOOS)
	}
	if (runtime.GOOS == "linux" || !o.PerUser) && os.Geteuid() != 0 {
		return errors.New("installing a boot service needs root: re-run with sudo (or use --user on macOS to start at login instead)")
	}
	content, err := Render(o)
	if err != nil {
		return err
	}
	path := Path(o)
	_ = Uninstall(o) // replace any previous install
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if o.LogDir != "" {
		if err := os.MkdirAll(o.LogDir, 0o755); err != nil {
			return err
		}
		chownToUser(o.LogDir, o.User)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		return err
	}
	if runtime.GOOS == "darwin" {
		return run("launchctl", "bootstrap", domain(o), path)
	}
	if err := run("systemctl", "daemon-reload"); err != nil {
		return err
	}
	return run("systemctl", "enable", "--now", "flipboardd.service")
}

// Uninstall stops the service and removes its file.
func Uninstall(o Options) error {
	path := Path(o)
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if runtime.GOOS == "darwin" {
		_ = run("launchctl", "bootout", domain(o)+"/"+Label)
	} else {
		_ = run("systemctl", "disable", "--now", "flipboardd.service")
	}
	return os.Remove(path)
}

func domain(o Options) string {
	if o.PerUser {
		return fmt.Sprintf("gui/%d", os.Getuid())
	}
	return "system"
}

func run(name string, args ...string) error {
	cmd := exec.Command(name, args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s %s: %v: %s", name, strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}
