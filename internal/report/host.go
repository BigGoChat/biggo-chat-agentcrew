// Package report supplies optional member information to the owner's dashboard.
package report

import (
	"net"
	"os"
	"regexp"
	"runtime"
	"strings"
	"syscall"
	"unicode"
	"unicode/utf8"
)

var ipv4 = regexp.MustCompile(`(?:[0-9]{1,3}\.){3}[0-9]{1,3}`)
var codename = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}-[a-z0-9]{6}$`)

func singleLine(s string, limit int) string {
	if !utf8.ValidString(s) || utf8.RuneCountInString(s) > limit || strings.IndexFunc(s, func(r rune) bool {
		return unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp)
	}) >= 0 {
		return ""
	}
	return s
}

func label(s string) string {
	if strings.ContainsAny(s, "/\\:") || ipv4.MatchString(s) {
		return ""
	}
	return strings.TrimSpace(singleLine(s, 128))
}

func measured(n int64) *int64 {
	if n < 0 || n > 1<<53-1 {
		return nil
	}
	return &n
}

func hostDisplay(custom string) Display {
	hostname, _ := os.Hostname()
	return Display{HostName: label(custom), Hostname: label(hostname), OS: runtime.GOOS, Arch: runtime.GOARCH}
}

func names(agents []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, name := range agents {
		if codename.MatchString(name) && !seen[name] {
			seen[name] = true
			out = append(out, name)
		}
		if len(out) == 1000 {
			break
		}
	}
	return out
}

func addresses() []string {
	var ips []string
	addrs, _ := net.InterfaceAddrs()
	for _, addr := range addrs {
		if ip, ok := addr.(*net.IPNet); ok && ip.IP.IsGlobalUnicast() {
			ips = append(ips, ip.IP.String())
		}
		if len(ips) == 64 {
			break
		}
	}
	return ips
}

func disk(dir string, r *Runtime) {
	var s syscall.Statfs_t
	if syscall.Statfs(dir, &s) != nil || s.Bsize <= 0 {
		return
	}
	block := uint64(s.Bsize)
	if uint64(s.Blocks) > (1<<53-1)/block || uint64(s.Bavail) > uint64(s.Blocks) {
		return
	}
	r.DiskTotal = measured(int64(uint64(s.Blocks) * block))
	r.DiskFree = measured(int64(uint64(s.Bavail) * block))
}
