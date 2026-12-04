package auth

import (
	"net/url"
	"os/exec"
)

// BrowserCommand names the program that opens a URL in the user's browser,
// or returns "" when torus should not try: over ssh, on a Linux host with no
// graphical session, on other systems, or when the opener isn't installed.
// The URL is always printed as well, so not opening one is never an error.
func BrowserCommand(goos string, getenv func(string) string, lookPath func(string) (string, error)) string {
	if getenv("SSH_CONNECTION") != "" || getenv("SSH_TTY") != "" {
		return ""
	}
	var name string
	switch goos {
	case "darwin":
		name = "open"
	case "linux":
		if getenv("DISPLAY") == "" && getenv("WAYLAND_DISPLAY") == "" {
			return ""
		}
		name = "xdg-open"
	default:
		return ""
	}
	path, err := lookPath(name)
	if err != nil {
		return ""
	}
	return path
}

// OpenBrowser starts command on link without waiting for it, and reports
// whether it started. Only http and https links are opened: the link comes
// from the site, and an opener would act on any scheme.
func OpenBrowser(command, link string) bool {
	if command == "" || !webURL(link) {
		return false
	}
	cmd := exec.Command(command, link)
	if err := cmd.Start(); err != nil {
		return false
	}
	go func() { _ = cmd.Wait() }() // reap it
	return true
}

func webURL(s string) bool {
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Host != ""
}
