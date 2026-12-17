package util

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

const MetricNS = "dddos"

var (
	PromReg = prometheus.NewRegistry()
	PromFac = promauto.With(PromReg)
)

// observer provides a convenient way to observe global variables
type observer struct {
	*prometheus.Desc
	get func() float64
}

// (implements prometheus.Collector)
func (o *observer) Describe(ch chan<- *prometheus.Desc) {
	ch <- o.Desc
}

// (implements prometheus.Collector)
func (o *observer) Collect(ch chan<- prometheus.Metric) {
	ch <- prometheus.MustNewConstMetric(
		o.Desc,
		prometheus.GaugeValue,
		o.get(),
	)
}

// Observe registers a prometheus.Gauge metric for get
func Observe(name, help string, get func() float64) {
	o := &observer{
		Desc: prometheus.NewDesc(
			prometheus.BuildFQName(MetricNS, "", name),
			help, nil, nil),
		get: get,
	}
	PromReg.MustRegister(o)
}
