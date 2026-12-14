package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"modbus-simulator/internal/model"
	"modbus-simulator/internal/sim"
	"modbus-simulator/internal/slave"
	"modbus-simulator/internal/state"
	"modbus-simulator/internal/web"
)

func main() {
	httpAddr := flag.String("http", "0.0.0.0:8080", "Alamat HTTP Web UI")
	dataPath := flag.String("data", "simulator-data.json", "Berkas penyimpanan state")
	modbusPort := flag.Int("port", 0, "Kunci port Modbus TCP (0 = ikut pengaturan)")
	seedPath := flag.String("seed", "", "Seed awal dari berkas JSON export")
	flag.Parse()

	var cfg model.Config
	var err error
	if *seedPath != "" {
		cfg, err = model.SeedFromFile(*seedPath)
	} else {
		cfg, err = model.LoadOrSample(*dataPath)
	}
	if err != nil {
		log.Fatalf("gagal memuat konfigurasi: %v", err)
	}

	var lockedPort uint16
	if *modbusPort > 0 && *modbusPort <= 65535 {
		lockedPort = uint16(*modbusPort)
	}

	app := state.NewApp(cfg, *dataPath, lockedPort)
	_ = slave.Start(app)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	go sim.Run(ctx, app)
	go app.TPS.StartSampler(ctx)

	srv := &http.Server{
		Addr:              *httpAddr,
		Handler:           web.Handler(app),
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		<-ctx.Done()
		app.TPS.Stop()
		app.StopActiveListener()
		app.Persist()
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutCtx)
	}()

	fmt.Printf("Modbus RTU Simulator UI aktif di http://%s\n", *httpAddr)
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatalf("gagal menjalankan HTTP server: %v", err)
	}
}
