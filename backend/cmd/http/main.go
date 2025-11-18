package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	"polycall/internal/abi"
	"polycall/internal/config"
	"polycall/internal/executor"
	"polycall/internal/provider"
)

func main() {
	logger := log.New(os.Stdout, "[polycall] ", log.LstdFlags|log.Lmsgprefix)

	providerFile := envOrDefault("POLYCALL_PROVIDER_REGISTRY", "providers.json")
	abiDir := envOrDefault("POLYCALL_ABI_DIR", "./internal/abi")
	reportDir := os.Getenv("POLYCALL_REPORT_DIR")
	if strings.TrimSpace(reportDir) == "" {
		reportDir = "./reports"
	}
	if reportDir == "-" {
		reportDir = ""
	}
	globalTimeout := parseDurationEnv("POLYCALL_GLOBAL_TIMEOUT", 15*time.Second, logger)
	httpAddr := envOrDefault("POLYCALL_HTTP_ADDR", ":8080")
	cors := parseAllowedOrigins(os.Getenv("POLYCALL_ALLOWED_ORIGINS"))

	providerConfigs, err := config.LoadProviders(providerFile)
	if err != nil {
		logger.Fatalf("load providers: %v", err)
	}
	registry, err := provider.NewRegistry(providerConfigs)
	if err != nil {
		logger.Fatalf("build provider registry: %v", err)
	}

	loader := abi.NewLoader(abiDir)
	exec := executor.New(registry, loader, reportDir, globalTimeout)

	srv := &server{
		exec:           exec,
		registry:       registry,
		logger:         logger,
		allowedOrigins: cors,
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", srv.healthz)
	mux.HandleFunc("/providers", srv.providers)
	mux.HandleFunc("/run", srv.run)

	server := &http.Server{
		Addr:              httpAddr,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}

	logger.Printf("listening on %s (providers: %d)", httpAddr, len(registry.List()))
	if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		logger.Fatalf("http server: %v", err)
	}
}

type server struct {
	exec           *executor.Executor
	registry       *provider.Registry
	logger         *log.Logger
	allowedOrigins []string
}

func (s *server) healthz(w http.ResponseWriter, r *http.Request) {
	if s.handleCORS(w, r) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *server) providers(w http.ResponseWriter, r *http.Request) {
	if s.handleCORS(w, r) {
		return
	}
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, fmt.Errorf("method %s not allowed", r.Method))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"providers": s.registry.List(),
	})
}

func (s *server) run(w http.ResponseWriter, r *http.Request) {
	if s.handleCORS(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, fmt.Errorf("method %s not allowed", r.Method))
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	defer r.Body.Close()

	var req executor.RunRequest
	dec := json.NewDecoder(r.Body)
	dec.UseNumber()
	if err := dec.Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, fmt.Errorf("decode request: %w", err))
		return
	}

	report, err := s.exec.Run(r.Context(), req)
	status := http.StatusOK
	if err != nil {
		s.logger.Printf("run error: %v", err)
		status = http.StatusBadGateway
	}
	payload := map[string]any{
		"report": report,
	}
	if err != nil {
		payload["error"] = err.Error()
	}
	writeJSON(w, status, payload)
}

func (s *server) handleCORS(w http.ResponseWriter, r *http.Request) bool {
	if len(s.allowedOrigins) == 0 {
		return false
	}
	origin := r.Header.Get("Origin")
	if origin == "" {
		return false
	}
	if originAllowed(origin, s.allowedOrigins) {
		w.Header().Set("Access-Control-Allow-Origin", origin)
		w.Header().Set("Vary", "Origin")
	}
	if r.Method == http.MethodOptions {
		w.Header().Set("Access-Control-Allow-Methods", "GET,POST,OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type,Authorization")
		w.WriteHeader(http.StatusNoContent)
		return true
	}
	return false
}

func originAllowed(origin string, allowed []string) bool {
	if len(allowed) == 0 {
		return false
	}
	for _, entry := range allowed {
		if entry == "*" || entry == origin {
			return true
		}
	}
	return false
}

func writeJSON(w http.ResponseWriter, status int, payload interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(payload); err != nil {
		log.Printf("write response: %v", err)
	}
}

func writeError(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]string{
		"error": err.Error(),
	})
}

func envOrDefault(key, fallback string) string {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return fallback
	}
	return value
}

func parseDurationEnv(key string, fallback time.Duration, logger *log.Logger) time.Duration {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return fallback
	}
	dur, err := time.ParseDuration(value)
	if err != nil {
		logger.Printf("invalid duration for %s (%s), using default %s", key, value, fallback)
		return fallback
	}
	return dur
}

func parseAllowedOrigins(value string) []string {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil
	}
	parts := strings.Split(value, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		p := strings.TrimSpace(part)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}
