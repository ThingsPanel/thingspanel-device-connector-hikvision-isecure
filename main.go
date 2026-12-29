package main

import (
	"context"
	"errors"
	sdk "github.com/thingspanel/device-connector-sdk-go"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
)

func heartbeat(ctx context.Context, p *sdk.PlatformClient) {
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	for {
		if err := p.Heartbeat(ctx); err != nil {
			if sdk.IsAuthFailure(err) {
				slog.Error("managed runtime identity rejected; heartbeat stopped")
				return
			}
			slog.Warn("heartbeat failed")
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
func main() {
	info := sdk.FromEnv()
	if info.ServiceIdentifier != "hikvision-isecure" || info.InstanceID == "" {
		slog.Error("CONNECTOR_SERVICE_IDENTIFIER must be hikvision-isecure and CONNECTOR_INSTANCE_ID is required")
		os.Exit(1)
	}
	h := newHandler(info)
	dir := getenv("ISCE_STATE_DIR")
	if dir == "" {
		dir = "/data"
	}
	store, err := openEventStore(dir)
	if err != nil {
		slog.Error("event state initialization failed", "error", err)
		os.Exit(1)
	}
	h.store = store
	sdkServer := sdk.NewServer(info, h)
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	go h.runTelemetry(ctx)
	go h.runEvents(ctx)
	go startReconciliation(ctx, sdkServer.Platform(), h)
	if info.BackendURL != "" {
		go heartbeat(ctx, sdkServer.Platform())
	}
	addr := info.ListenAddr
	if addr == "" {
		addr = ":9001"
	}
	srv := &http.Server{Addr: addr, Handler: h.wrap(sdkServer), ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 45 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 16 << 10}
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdown)
	}()
	slog.Info("iSecure connector listening", "addr", addr)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		slog.Error("HTTP listener failed")
		os.Exit(1)
	}
}
