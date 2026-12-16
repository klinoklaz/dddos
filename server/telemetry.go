package server

import (
	"context"
	"net/http"
	_ "net/http/pprof"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"go.uber.org/zap"

	"github.com/klinoklaz/dddos/config"
	"github.com/klinoklaz/dddos/logger"
	"github.com/klinoklaz/dddos/util"
)

type shutdownFunc func(*http.Server)

// NewShutdownFunc creates a function that registers a graceful
// shutdown on http.Server. wg should wait in main function
func NewShutdownFunc(exit <-chan util.Void,
	wg *sync.WaitGroup) shutdownFunc {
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

func Telemetry(shutdown shutdownFunc) {
	cfg := config.Server()
	if cfg.Telemetry == "" {
		return
	}

	r := prometheus.NewRegistry()
	r.MustRegister(
		collectors.NewGoCollector(),
		collectors.NewProcessCollector(
			collectors.ProcessCollectorOpts{}),
	)

	var mux *http.ServeMux
	if cfg.TelemetryPprof {
		mux = http.DefaultServeMux
	} else {
		mux = http.NewServeMux()
	}
	mux.Handle("/metrics", promhttp.HandlerFor(r,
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
