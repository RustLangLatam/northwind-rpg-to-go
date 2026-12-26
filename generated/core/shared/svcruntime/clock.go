package svcruntime

import (
	"fmt"
	"strings"
	"time"
	_ "time/tzdata" // the zone database is linked in: distroless images carry no zoneinfo

	applog "milton_prism/pkg/log"
)

// Environment variables of the business clock.
const (
	EnvServiceTimeZone = "SERVICE_TIME_ZONE" // IANA zone of the source system, e.g. Europe/Madrid
	EnvTZ              = "TZ"                // used when SERVICE_TIME_ZONE is unset
	// Replays and tests only (ADR-0072 amendment 12): the instant the business clock
	// starts at, RFC 3339 with an offset. Honoured only with EnvClockStartAck set to
	// ClockStartAck and a loopback gRPC bind; otherwise the service refuses to start.
	EnvClockStart    = "SVC_CLOCK_START"
	EnvClockStartAck = "SVC_CLOCK_START_ACK"
)

// ClockStartAck is the one value of SVC_CLOCK_START_ACK that lets SVC_CLOCK_START move
// the clock: a phrase, not a boolean, so no "true" copied between files turns it on.
const ClockStartAck = "replay-only"

// Clock is the business clock: the time of the source system's local zone. A COBOL
// ACCEPT FROM DATE/TIME or CURRENT-DATE reads this clock, never time.Now() in UTC.
type Clock struct {
	loc *time.Location
	now func() time.Time
}

// ClockFromEnv reads the zone from SERVICE_TIME_ZONE, else TZ. Neither set is an
// error: the zone is a fact of the source system and must be declared.
//
// SVC_CLOCK_START moves the clock to a recorded instant for a replay of a recorded
// session (the recording's dates then match): the clock starts there and advances with
// the elapsed time, so reads stay ordered and distinct. It is refused unless
// SVC_CLOCK_START_ACK is ClockStartAck and the gRPC server binds loopback (a moved
// business date is only served on the host's loopback, not on the pod network), and
// it is logged as a warning at start.
func ClockFromEnv(getenv func(string) string) (Clock, error) {
	start, ok, err := clockStartFromEnv(getenv)
	if err != nil {
		return Clock{}, err
	}
	source := EnvServiceTimeZone
	name := strings.TrimSpace(getenv(EnvServiceTimeZone))
	if name == "" {
		source = EnvTZ
		name = strings.TrimPrefix(strings.TrimSpace(getenv(EnvTZ)), ":")
	}
	if name == "" {
		return Clock{}, fmt.Errorf("svcruntime: %s (or %s) must name the source system's time zone, e.g. Europe/Madrid", EnvServiceTimeZone, EnvTZ)
	}
	if strings.EqualFold(name, "Local") {
		return Clock{}, fmt.Errorf("svcruntime: time zone %q is the host's zone, which a container does not declare; name an IANA zone such as Europe/Madrid", name)
	}
	loc, err := time.LoadLocation(name)
	if err != nil {
		return Clock{}, fmt.Errorf("svcruntime: time zone %q is not a known IANA zone (%s): %w", clip(name), source, err)
	}
	if !ok {
		applog.Infof("svcruntime: business clock zone=%s (from %s)", loc, source)
		return NewClock(loc, nil), nil
	}
	applog.Warningf("svcruntime: REPLAY CLOCK: %s moves the business clock to %s (zone %s); never in a deployment", EnvClockStart, start.Format(time.RFC3339), loc)
	return NewClock(loc, startedAt(start, time.Now(), time.Now)), nil
}

// clockStartFromEnv reads SVC_CLOCK_START and checks its guards. Errors name the
// variables, never the value.
func clockStartFromEnv(getenv func(string) string) (time.Time, bool, error) {
	raw := strings.TrimSpace(getenv(EnvClockStart))
	ack := strings.TrimSpace(getenv(EnvClockStartAck))
	if raw == "" {
		return time.Time{}, false, nil
	}
	if ack != ClockStartAck {
		return time.Time{}, false, fmt.Errorf("svcruntime: %s is set but %s is not %q: the clock start is for replays and tests only", EnvClockStart, EnvClockStartAck, ClockStartAck)
	}
	start, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return time.Time{}, false, fmt.Errorf("svcruntime: %s must be an RFC 3339 instant with its offset, e.g. 2026-12-24T11:53:55-06:00", EnvClockStart)
	}
	// The bind ConfigFromEnv uses: GRPC_HOST, else the pod address with TLS and loopback
	// without. (config.go is hash-pinned in gopolicy; this stays here.)
	host := strings.TrimSpace(getenv(EnvGRPCHost))
	if host == "" {
		host = "127.0.0.1"
		if strings.TrimSpace(getenv(EnvTLSCertFile)) != "" {
			host = "0.0.0.0"
		}
	}
	if !isLoopback(host) {
		return time.Time{}, false, fmt.Errorf("svcruntime: %s needs a loopback %s: a replay clock is served on loopback only", EnvClockStart, EnvGRPCHost)
	}
	return start, true, nil
}

// startedAt is a clock that reads start at the instant wallAtStart and then advances
// as wall does.
func startedAt(start, wallAtStart time.Time, wall func() time.Time) func() time.Time {
	return func() time.Time { return start.Add(wall().Sub(wallAtStart)) }
}

// clip keeps a zone name from an environment variable short in an error message.
func clip(s string) string {
	if len(s) > 64 {
		return s[:64] + "..."
	}
	return s
}

// NewClock returns a clock in loc (nil panics). now nil is time.Now; tests pass a
// fixed function.
func NewClock(loc *time.Location, now func() time.Time) Clock {
	if loc == nil {
		panic("svcruntime: NewClock needs a location")
	}
	if now == nil {
		now = time.Now
	}
	return Clock{loc: loc, now: now}
}

// Now is the current time in the clock's zone. A zero Clock panics: a clock without
// a declared zone would silently answer in UTC.
func (c Clock) Now() time.Time {
	loc := c.Location()
	return c.now().In(loc)
}

// Location is the clock's zone. A zero Clock panics.
func (c Clock) Location() *time.Location {
	if c.loc == nil || c.now == nil {
		panic("svcruntime: zero Clock; build it with ClockFromEnv or NewClock")
	}
	return c.loc
}
