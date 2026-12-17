package egress

import (
	"maps"
	"net/http"
	"slices"
	"strings"
)

// IsTransportHeader reports headers reserved for the HTTP transport.
func IsTransportHeader(name string) bool {
	switch strings.ToLower(name) {
	case "host", "content-length", "transfer-encoding", "connection", "keep-alive",
		"proxy-connection", "te", "trailer", "upgrade":
		return true
	default:
		return false
	}
}

// SetCustomHeaders applies additional headers before the caller's fixed
// headers. The lexicographically last spelling wins case collisions.
func SetCustomHeaders(dst http.Header, headers map[string]string) {
	for _, name := range slices.Sorted(maps.Keys(headers)) {
		if !IsTransportHeader(name) {
			dst.Set(name, headers[name])
		}
	}
}
