package server

import (
	"context"
	"net/http"
	_ "net/http/pprof"
	"net/url"
	"os"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"go.uber.org/zap"

	"github.com/klinoklaz/dddos/config"
	"github.com/klinoklaz/dddos/logger"
	"github.com/klinoklaz/dddos/misc"
)

var (
	upstreamStat = misc.PromFac.NewCounterVec(prometheus.CounterOpts{
		Namespace: misc.MetricNS,
		Name:      "upstream_hit_total",
		Help:      "Total requests hit upstream target",
	}, []string{"target", "method", "status", "reason"})

	// stats on cached requests will be implemented elsewhere
	// because cache pool already has the information, the
	// remaining task is just storing the association between
	// request info and cache keys somewhere

	telemetryEnabled bool

	inflightTotal  atomic.Int64
	inflightCached atomic.Int64

	fetchLatency = misc.PromFac.NewHistogramVec(prometheus.HistogramOpts{
		Namespace: misc.MetricNS,
		Name:      "upstream_latency_seconds",
		Help:      "Upstream target response latency in seconds",
		Buckets:   []float64{0.05, 0.1, 0.25, 0.5, 1, 2, 5, 10, 15, 30},
		// bucket number is logically bound by FetchTimeout
		NativeHistogramBucketFactor: 1.1,
	}, []string{"target", "has_error"})
)

func ifc() ([]string, float64) {
	return []string{"y"}, // cached = yes
		float64(inflightCached.Load())
}

func ifu() ([]string, float64) {
	return []string{"n"}, // cached = no
		// not perfectly accurate
		float64(inflightTotal.Load() - inflightCached.Load())
}

type statWriter struct {
	http.ResponseWriter
	l prometheus.Labels
}

func (sw *statWriter) Unwrap() http.ResponseWriter {
	return sw.ResponseWriter
}

func (sw *statWriter) WriteHeader(code int) {
	sw.l["status"] = strconv.Itoa(code)
	sw.ResponseWriter.WriteHeader(code)
}

// hookStatistic adds behavior to handler to collect metrics
// of requests hitting upstream
func hookStatistic(
	r *http.Request, w http.ResponseWriter, remark string,
) (sw http.ResponseWriter, record func(error)) {
	// save some trouble if not enabled at all, since
	// these are more complex than cache metrics
	if !telemetryEnabled {
		return w, func(error) {}
	}
	tg := r.Context().Value(misc.VoidVal).(*url.URL)
	uLabels := prometheus.Labels{
		"target": tg.Scheme + "://" + tg.Host,
		"method": r.Method,
		"reason": remark,
	}
	fLabels := prometheus.Labels{
		"target": uLabels["target"],
	}
	start := time.Now()
	return &statWriter{w, uLabels}, func(err error) {
		// only count real upstream error
		if uLabels["status"] == "" {
			if err != nil {
				uLabels["status"] = "error"
				fLabels["has_error"] = "y"
			} else {
				// implicit Write()?
				uLabels["status"] = "200"
				fLabels["has_error"] = "n"
			}
		}
		upstreamStat.With(uLabels).Inc()
		fetchLatency.With(fLabels).Observe(time.Since(start).Seconds())
	}
}

// NewShutdownFunc creates a function that registers a graceful
// shutdown on http.Server. wg should wait in main function
func NewShutdownFunc(exit <-chan misc.Void,
	wg *sync.WaitGroup) func(*http.Server) {
	return func(srv *http.Server) {
		wg.Go(func() {
			<-exit
			ctx, cancel := context.WithTimeout(
				context.Background(), 5*time.Second)
			defer cancel()
			srv.Shutdown(ctx)
		})
	}
}

func Telemetry(shutdown func(*http.Server)) {
	cfg := config.Server()
	if cfg.Telemetry == "" {
		return
	}
	telemetryEnabled = true

	misc.PromReg.MustRegister(
		collectors.NewGoCollector(),
		collectors.NewProcessCollector(
			collectors.ProcessCollectorOpts{}),
	)
	misc.WatchMulti(
		"in_flight_requests",
		"Current number of in-flight HTTP requests",
		[]string{"cached"},
		[]func() ([]string, float64){ifc, ifu})

	var mux *http.ServeMux
	// not a user-facing feature so no config option
	if os.Getenv("DDDOS_PPROF") == "1" {
		mux = http.DefaultServeMux
	} else {
		mux = http.NewServeMux()
	}
	mux.Handle("/metrics", promhttp.HandlerFor(misc.PromReg,
		promhttp.HandlerOpts{
			CoalesceGather: true,
			// http.Server's timeout closes connection abruptly
			Timeout: max(cfg.ReadTimeout.Val, cfg.WriteTimeout.Val),
		}))

	srv := &http.Server{Addr: cfg.Telemetry, Handler: mux}
	shutdown(srv)
	logger.Get().Sugar().
		Infof("starting telemetry server at %s", cfg.Telemetry)
	err := srv.ListenAndServe()
	if err != http.ErrServerClosed {
		logger.Get().Error("can not start telemetry server", zap.Error(err))
	}
}
