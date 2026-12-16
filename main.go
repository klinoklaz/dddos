package main

import (
	"flag"
	"fmt"
	"os"
	"os/signal"
	"runtime/debug"
	"sync"
	"syscall"

	"go.uber.org/zap"

	"github.com/klinoklaz/dddos/config"
	"github.com/klinoklaz/dddos/logger"
	"github.com/klinoklaz/dddos/server"
	"github.com/klinoklaz/dddos/turnstile"
	"github.com/klinoklaz/dddos/util"
)

func main() {
	var configFile, target, configDump string
	flag.StringVar(&configFile, "f", "", "Specify a config file")
	flag.StringVar(&target, "t", "", "Specify a target url")
	flag.StringVar(&configDump, "g", "",
		"Generate or replicate config with specified format (json/yaml)")
	flag.Parse()

	if len(os.Args) < 2 {
		flag.Usage()
		return
	}
	if configDump != "" {
		var err error
		if configFile != "" {
			_, err = config.LoadFile(configFile)
		}
		if target != "" {
			_, err = config.LoadSimple(target)
		}
		if err == nil {
			err = config.Dump(os.Stdout, configDump == "json")
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
		}
		return
	}

	if configFile == "" {
		prepare(target, true)
	} else {
		prepare(configFile, false)
	}
	// handle systemctl reload
	reload := make(chan os.Signal, 1)
	signal.Notify(reload, syscall.SIGHUP)
	go func() {
		for range reload {
			prepare("", false)
		}
	}()
	// flush logs
	defer func() { logger.Get().Sync() }()

	if info, ok := debug.ReadBuildInfo(); ok {
		logger.Get().Sugar().Infof("dddos %s", info.Main.Version)
	}

	shutdown := make(chan os.Signal, 1)
	exit := make(chan util.Void)
	signal.Notify(shutdown, syscall.SIGTERM, syscall.SIGINT)
	var wg sync.WaitGroup
	defer wg.Wait()
	f := server.NewShutdownFunc(exit, &wg)
	wg.Go(func() { server.Telemetry(f) })
	wg.Go(func() { server.ListenHTTP(f) })
	go func() {
		sig := <-shutdown
		logger.Get().Info("shutting down", zap.String("cause", sig.String()))
		close(exit) // broadcast exit event
	}()
}

func prepare(targetOrFile string, isTarget bool) {
	isReload := targetOrFile == ""
	var load config.LoadFunc
	if isReload {
		load = config.ReloadFile
	} else if isTarget {
		load = config.LoadSimple
	} else {
		load = config.LoadFile
	}
	cfg, err := load(targetOrFile)

	logger.Init() // need a default logger even config has error
	switch {
	case err != nil && isTarget:
		logger.Get().Fatal("invalid target", zap.Error(err))
	case err != nil && !isReload:
		if y, ok := err.(config.YAMLParserError); ok {
			fmt.Fprintln(os.Stderr, y.FormatError(true, true))
			os.Exit(1)
		}
		logger.Get().Fatal("invalid config", zap.Error(err))
	case err == nil && isReload:
		logger.Get().Info("config reloaded")
	case err != nil && isReload:
		logger.Get().Warn(
			"can't reload config, nothing changed", zap.Error(err))
		return
	}

	turnstile.Init()
	if cfg != nil {
		logger.Get().Debug("current config", zap.Any("values", cfg))
	}
}
