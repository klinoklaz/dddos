package misc

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

const MetricNS = "dddos"

var (
	PromReg = prometheus.NewRegistry()
	PromFac = promauto.With(PromReg)
)

// watcher provides a convenient way to monitor global variables
type watcher struct {
	*prometheus.Desc
	get  func() float64
	gets []func() ([]string, float64)
}

// (implements prometheus.Collector)
func (w *watcher) Describe(ch chan<- *prometheus.Desc) {
	ch <- w.Desc
}

// (implements prometheus.Collector)
func (w *watcher) Collect(ch chan<- prometheus.Metric) {
	if w.get != nil {
		ch <- prometheus.MustNewConstMetric(
			w.Desc,
			prometheus.GaugeValue,
			w.get(),
		)
		return
	}
	for _, get := range w.gets {
		labels, value := get()
		ch <- prometheus.MustNewConstMetric(
			w.Desc,
			prometheus.GaugeValue,
			value,
			labels...,
		)
	}
}

// Watch registers a prometheus.Gauge metric for get
func Watch(name, help string, get func() float64) {
	w := &watcher{
		Desc: prometheus.NewDesc(
			prometheus.BuildFQName(MetricNS, "", name),
			help, nil, nil),
		get: get,
	}
	PromReg.MustRegister(w)
}

// WatchMulti can be used to monitor multiple global
// variables as a single labeled gauge metric
func WatchMulti(
	name, help string,
	labels []string,
	gets []func() ([]string, float64),
) {
	w := &watcher{
		Desc: prometheus.NewDesc(
			prometheus.BuildFQName(MetricNS, "", name),
			help, labels, nil),
		gets: gets,
	}
	PromReg.MustRegister(w)
}
