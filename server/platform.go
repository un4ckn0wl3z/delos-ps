package main

import (
	"net"
	"os"
	"path/filepath"
	"runtime"
	"time"
)

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func defaultDataDir() string {
	if runtime.GOOS != "linux" {
		if d, err := os.UserConfigDir(); err == nil {
			return filepath.Join(d, "DelosPS")
		}
	}
	if h, err := os.UserHomeDir(); err == nil {
		return filepath.Join(h, "delos-ps", "data")
	}
	return "delos-ps-data"
}

// serverAsset: this platform's server file in a release (see release.yml).
func serverAsset() string {
	n := "delos-ps-server-" + runtime.GOOS + "-" + runtime.GOARCH
	if runtime.GOOS == "windows" {
		n += ".exe"
	}
	return n
}

// listenRetry: after a restart the old process may still hold the port for a moment.
func listenRetry(addr string) (net.Listener, error) {
	var err error
	for i := 0; i < 40; i++ {
		var ln net.Listener
		if ln, err = net.Listen("tcp", addr); err == nil {
			return ln, nil
		}
		time.Sleep(250 * time.Millisecond)
	}
	return nil, err
}

func portOf(listen string) string {
	if _, p, err := net.SplitHostPort(listen); err == nil {
		return ":" + p
	}
	return ""
}
