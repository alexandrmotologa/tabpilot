package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/alexandrmotologa/tabpilot/backend/internal/ai"
	"github.com/alexandrmotologa/tabpilot/backend/internal/relay"
	"github.com/alexandrmotologa/tabpilot/backend/internal/security"
	"github.com/alexandrmotologa/tabpilot/backend/internal/server"
	"github.com/alexandrmotologa/tabpilot/backend/internal/store"
)

func main() {
	defaultPort := envInt("TABPILOT_PORT", 8787)
	defaultDB := envStr("TABPILOT_DB_PATH", "tabpilot.db")
	defaultAllowLocal := envBool("TABPILOT_ALLOW_LOCAL_N8N", false)
	defaultRPM := envInt("TABPILOT_LLM_RPM", 30)

	port := flag.Int("port", defaultPort, "HTTP listen port on 127.0.0.1")
	dbPath := flag.String("db", defaultDB, "SQLite WAL database file path")
	allowLocal := flag.Bool("allow-local-n8n", defaultAllowLocal, "Allow webhook targets on loopback (127.0.0.1 / localhost) for local n8n and test receiver")
	llmRPM := flag.Int("llm-rpm", defaultRPM, "Maximum LLM extraction calls per minute")
	flag.Parse()

	st, err := store.Open(*dbPath)
	if err != nil {
		log.Fatalf("failed to open sqlite store: %v", err)
	}
	defer st.Close()

	rl := security.NewRateLimiter(*llmRPM)
	ext := ai.NewExtractor(ai.ConfigFromEnv(rl))
	hmacSecret := os.Getenv("TABPILOT_HMAC_SECRET")
	rel := relay.NewService(st, hmacSecret, *allowLocal)

	srv := server.New(st, ext, rel, *allowLocal, os.Getenv("TABPILOT_API_TOKEN"))

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	go rel.StartWorker(ctx)

	addr := fmt.Sprintf("127.0.0.1:%d", *port)
	httpServer := &http.Server{
		Addr:              addr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = httpServer.Shutdown(shutdownCtx)
	}()

	log.Printf("tabpilot-daemon listening on http://%s (allowLocalN8N=%v, db=%s)", addr, *allowLocal, *dbPath)
	if err := httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatalf("http server error: %v", err)
	}
}

func envStr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func envInt(key string, fallback int) int {
	if v := os.Getenv(key); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return fallback
}

func envBool(key string, fallback bool) bool {
	if v := os.Getenv(key); v != "" {
		if b, err := strconv.ParseBool(v); err == nil {
			return b
		}
	}
	return fallback
}
