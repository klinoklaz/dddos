package misc

import (
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"regexp"
	"strconv"
	"strings"
)

// NotMyError are errors that can be deliberately triggered by client
type NotMyError struct {
	error
	excuse string
}

func (c *NotMyError) Unwrap() error {
	return c.error
}

func (c *NotMyError) MsgSuffix() string {
	if c == nil {
		return ""
	}
	return " (" + c.excuse + ")"
}

func ShiftBlame(e error, excuse string) *NotMyError {
	return &NotMyError{e, excuse}
}

type Void struct{}

var VoidVal = Void{}

func GetRealIP(r *http.Request, header string) string {
	if header == "" {
		return r.RemoteAddr
	}
	if header == "X-Forwarded-For" {
		ip, _, _ := strings.Cut(r.Header.Get(header), ",")
		return ip
	}
	return r.Header.Get(header)
}

func GetParsedRealIP(r *http.Request, header string) (
	netip.Addr, error) {
	str := GetRealIP(r, header)
	ip, err := netip.ParseAddr(str)
	if err == nil {
		return ip, nil
	}
	str, _, err = net.SplitHostPort(str)
	if err != nil {
		return netip.Addr{}, err
	}
	return netip.ParseAddr(str)
}

var bUnits = []string{"B", "KB", "MB", "GB", "TB"}

// ByteSize turns integer size into human readable string,
// e.g. 1024 -> 1KB, 1048576 -> 1MB, etc.
func ByteSize(bytes int) string {
	size := float64(bytes)
	var i int
	for i < len(bUnits)-1 {
		if size < 1024. {
			break
		}
		i++
		size /= 1024.
	}
	return strconv.FormatFloat(size, 'f', 2, 64) + bUnits[i]
}

var bParser = regexp.MustCompile(
	`^\s*([0-9]+(?:\.[0-9]*)?)\s*([kKmMgGtT]?)[bB]?\s*$`)

// ParseByteSize turns string into interger size, e.g.
// 1k|1K|1KB -> 1024, etc.
func ParseByteSize(size string) (int, error) {
	match := bParser.FindStringSubmatch(size)
	if len(match) < 3 {
		return 0, fmt.Errorf("invalid size format: %s", size)
	}
	digits, err := strconv.ParseFloat(match[1], 64)
	if err != nil {
		return 0, err
	}
	unit := strings.ToUpper(match[2])
	switch unit {
	case "K":
		return int(digits * 1024), nil
	case "M":
		return int(digits * 1024 * 1024), nil
	case "G":
		return int(digits * 1024 * 1024 * 1024), nil
	case "T":
		return int(digits * 1024 * 1024 * 1024 * 1024), nil
	}
	return int(digits), nil // treat pure numbers as if suffixed by [bB]
}
