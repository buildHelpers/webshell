package terminal

import (
	"net/netip"
	"net/url"
	"strconv"
	"strings"
)

// canonicalOrigin returns a serialized HTTPS origin, or an empty string for
// invalid input. The hostname and any non-default port remain part of the origin.
func canonicalOrigin(raw string) string {
	if strings.ContainsAny(raw, "#,%") {
		return ""
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme != "https" || parsed.User != nil || parsed.Path != "" ||
		parsed.ForceQuery || parsed.RawQuery != "" || strings.HasSuffix(parsed.Host, ":") {
		return ""
	}
	host := parsed.Hostname()
	if host == "" {
		return ""
	}
	if strings.HasPrefix(parsed.Host, "[") {
		ip, err := netip.ParseAddr(host)
		if err != nil || !ip.Is6() {
			return ""
		}
		host = "[" + ip.String() + "]"
	} else {
		if strings.HasPrefix(host, ".") || strings.Contains(host, "..") {
			return ""
		}
		for _, char := range host {
			if !strings.ContainsRune("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-_.", char) {
				return ""
			}
		}
		host = strings.ToLower(host)
	}
	if port := parsed.Port(); port != "" {
		number, err := strconv.ParseUint(port, 10, 16)
		if err != nil || number == 0 {
			return ""
		}
		if number != 443 {
			host += ":" + strconv.FormatUint(number, 10)
		}
	}
	return "https://" + host
}
