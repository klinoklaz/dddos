package cache

import (
	"context"
	"errors"
	"math"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/zeebo/xxh3"

	"github.com/klinoklaz/dddos/misc"
)

var clock atomic.Uint32 // reduce sys time queries

func advance() {
	for {
		time.Sleep(time.Second)
		clock.Add(1)
	}
}

const (
	interval = 3600
	// EMA factor (24 periods, 1h/period)
	smoothing = 2. / (24 + 1)
)

// counter is the frequency counter
type counter struct {
	mu   sync.Mutex
	meta int32 // 1-bit init mark + 31-bit timestamp
	ema  uint32
	cnt  atomic.Uint32
}

func (c *counter) init() {
	t := clock.Load()
	c.meta = (-1 << 31) | int32(t)
}

// update calculates the EMA for completed periods
func (c *counter) update() {
	// only one in multiple concurrent
	// updates needs to succeed
	if !c.mu.TryLock() {
		return
	}
	defer c.mu.Unlock()
	t := clock.Load()
	ts := uint32(c.meta) & math.MaxInt32
	elapsed := t - ts
	// incomplete period
	if elapsed < interval {
		return
	}
	cnt := c.cnt.Load()
	var ema float64
	// first bit set means previous period not exist
	if c.meta < 0 {
		ema = float64(cnt)
	} else {
		ema = float64(c.ema)
	}
	ema = smoothing*float64(cnt) + ema*(1-smoothing)
	// take care of empty periods, chronology:
	// last update -> cnt incr -> n empty periods -> now
	if n := elapsed / interval; n > 1 {
		ema *= math.Pow(1-smoothing, float64(n-1))
	}
	c.cnt.Add(^(cnt - 1)) // subtract old value
	c.ema = uint32(ema)
	c.meta = int32(t) & math.MaxInt32
}

func (c *counter) count() {
	c.update()
	c.cnt.Add(1)
}

// realtime calculates an estimated EMA at arbitrary point in time
func (c *counter) realtime() uint32 {
	c.mu.Lock()
	defer c.mu.Unlock()
	t := clock.Load()
	ts := uint32(c.meta) & math.MaxInt32
	elapsed := t - ts
	if elapsed == 0 {
		return c.ema
	}
	n := elapsed / interval
	// calculate last full period EMA
	cnt := c.cnt.Load()
	var ema float64
	if c.meta < 0 {
		if n < 1 {
			return cnt * interval / elapsed
		}
		ema = float64(cnt)
	} else {
		ema = float64(c.ema)
	}
	// chronology:
	// last update -> cnt incr -> n empty periods
	// -> incomplete empty period -> now
	if n >= 1 {
		ema = smoothing*float64(cnt) + ema*(1-smoothing)
		ema *= math.Pow(1-smoothing, float64(n-1))
		cnt = 0
	}
	r := float64(elapsed%interval) / float64(interval)
	if r == 0 {
		return uint32(ema)
	}
	// apply Continuous Time-Weighted Decay:
	// realtime soomthing factor is proportional to the constant one
	factor := 1 - math.Pow(1-smoothing, r)
	// cnt / r = full period estimation
	return uint32(float64(cnt)/r*factor + ema*(1-factor))
}

type Hash = xxh3.Uint128

type Entry struct {
	Body       []byte
	Header     http.Header
	StatusCode int

	ready  atomic.Pointer[chan misc.Void]
	hit    counter
	digest Hash // Body hash, for deduplication
}

func newEntry() *Entry {
	e := &Entry{}
	e.hit.init()
	ch := make(chan misc.Void)
	e.ready.Store(&ch)
	return e
}

// cmp defines ordering of entries in LFU eviction
// (not concurrent safe)
func (e *Entry) cmp(ee *Entry) int {
	return int(int64(e.hit.realtime()) - int64(ee.hit.realtime()))
}

// admitted can be used to determine if Entry
// is in a consistent state (safe to delete)
func (e *Entry) admitted() bool {
	return e.ready.Load() == nil
}

func (e *Entry) admit() {
	// gc the runtime hchan to save a little space
	// and also serves as a state flag
	e.ready.Store(nil)
}

// hSize returns estimated header byte size,
// this is usable only after entry admitted to pool
func (e *Entry) hSize() int {
	size := 0
	for k, vs := range e.Header {
		size += len(k)
		for _, v := range vs {
			size += len(v)
		}
	}
	return size
}

func (e *Entry) Wait(ctx context.Context) error {
	ready := e.ready.Load() // get a local copy
	if ready == nil {
		return nil
	}
	select {
	case <-*ready:
		return nil
	case <-ctx.Done():
		return errors.New(
			"request cancelled while waiting for upstream response")
	}
}
