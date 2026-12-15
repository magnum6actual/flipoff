// Package mdns announces the Flipboard server on the local network with
// DNS-SD over multicast DNS (Bonjour), so Apple TVs find it automatically,
// the same way Plex servers show up.
//
// On macOS the system's mDNSResponder is used through the dns-sd tool, which
// is the most robust option there (it already owns port 5353 and handles
// sleep/wake and interface changes). Elsewhere, or if dns-sd is missing, a
// small built-in responder is used.
package mdns

import (
	"context"
	"log"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// ServiceType is the DNS-SD service type of Flipboard servers.
const ServiceType = "_flipboard._tcp"

// Service describes what to advertise.
type Service struct {
	Instance string   // human-readable name, e.g. "Flipboard on Mac mini"
	Port     int      // TCP port of the HTTP/WebSocket server
	TXT      []string // key=value pairs
	HostID   string   // stable id used for the built-in responder's host name
}

// Advertise announces svc until ctx is cancelled.
func Advertise(ctx context.Context, svc Service) error {
	svc.Instance = sanitizeInstance(svc.Instance)
	if runtime.GOOS == "darwin" {
		if path, err := exec.LookPath("dns-sd"); err == nil {
			go runDNSSD(ctx, path, svc)
			return nil
		}
	}
	r, err := newResponder(svc)
	if err != nil {
		return err
	}
	go r.run(ctx)
	return nil
}

// sanitizeInstance keeps the instance name a single valid DNS label.
func sanitizeInstance(s string) string {
	s = strings.ReplaceAll(strings.TrimSpace(s), ".", "-")
	if s == "" {
		s = "Clatterbox"
	}
	if len(s) > 63 {
		s = s[:63]
	}
	return s
}

func runDNSSD(ctx context.Context, path string, svc Service) {
	backoff := time.Second
	for ctx.Err() == nil {
		args := append([]string{"-R", svc.Instance, ServiceType, "local", strconv.Itoa(svc.Port)}, svc.TXT...)
		cmd := exec.CommandContext(ctx, path, args...)
		start := time.Now()
		err := cmd.Run()
		if ctx.Err() != nil {
			return
		}
		log.Printf("mdns: dns-sd exited (%v); restarting", err)
		if time.Since(start) > time.Minute {
			backoff = time.Second
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		if backoff < 30*time.Second {
			backoff *= 2
		}
	}
}
