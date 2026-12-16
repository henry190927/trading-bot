// Command web is the Gin-based UI for the trading-bot bot. Renders an analyze
// dashboard with click-to-copy price buttons; future phases add journal CRUD,
// validate forms, live logs, and charts.
//
// Bind via WEB_BIND env var (e.g. "100.x.x.x:8080" for Tailscale-only
// access on the VPS). Defaults to ":8080" (all interfaces) for local dev.
package main

import (
	"context"
	"embed"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	_ "net/http/pprof" // registers /debug/pprof/* on DefaultServeMux
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/henry190927/trading-bot/ai"
	"github.com/henry190927/trading-bot/bingx"
	"github.com/henry190927/trading-bot/config"
	"github.com/henry190927/trading-bot/earnings"
	"github.com/henry190927/trading-bot/econcal"
	"github.com/henry190927/trading-bot/indicator"
	"github.com/henry190927/trading-bot/macro"
	"github.com/henry190927/trading-bot/venue"
	"github.com/henry190927/trading-bot/venue/bingxvenue"
	"github.com/henry190927/trading-bot/venue/twsevenue"
)

//go:embed templates/*.html static
var assets embed.FS

// readyMaxAgeSec is how stale the hub's last broadcast may be before /readyz
// reports not-ready. Generous on purpose: the hub refreshes far more often, so
// crossing this means something is actually wrong, not that we were unlucky.
const readyMaxAgeSec = 120

func main() {
	config.LoadDotEnv()

	bind := os.Getenv("WEB_BIND")
	if bind == "" {
		bind = ":8080"
	}

	// VOL_PROFILE_BODY_WEIGHT (e.g. "0.7") routes that fraction of each
	// candle's volume into its body range when building POC/HVN. Default
	// empty/0 = legacy uniform-over-HL. Surfaced as env var for live A/B
	// since the backtest can't measure it (POC/HVN don't drive trade
	// decisions, only the dashboard's diagnose row).
	if v := os.Getenv("VOL_PROFILE_BODY_WEIGHT"); v != "" {
		var bw float64
		if _, err := fmt.Sscanf(v, "%f", &bw); err == nil && bw > 0 && bw < 1 {
			indicator.BodyWeight = bw
			log.Printf("volume profile body-weighting enabled: %.2f", bw)
		}
	}

	gin.SetMode(gin.ReleaseMode)
	r := gin.New()
	r.Use(gin.Recovery())
	r.Use(requestLogger())
	// Static assets are embedded (go:embed) → zero modtime → http.FileServer
	// emits no Last-Modified/ETag, so browsers heuristic-cache style.css and
	// miss deploys. Force revalidation so CSS/JS changes always show up.
	r.Use(func(c *gin.Context) {
		p := c.Request.URL.Path
		if len(p) >= 8 && p[:8] == "/static/" {
			c.Header("Cache-Control", "no-cache")
		}
		c.Next()
	})

	// Embedded templates + static assets so the binary is self-contained.
	// Templates are parsed once per language (i18n.go); pages render through
	// srv.page, never c.HTML.
	dicts, err := loadDicts(i18nFS)
	if err != nil {
		log.Fatalf("i18n: %v", err)
	}
	pages, err := parsePages(assets, dicts)
	if err != nil {
		log.Fatalf("templates: %v", err)
	}
	staticFS, err := fs.Sub(assets, "static")
	if err != nil {
		log.Fatalf("static fs: %v", err)
	}
	r.StaticFS("/static", http.FS(staticFS))

	bxClient := bingx.New(os.Getenv("BINGX_API_KEY"), os.Getenv("BINGX_API_SECRET"))
	if os.Getenv("BINGX_DRY_RUN") == "true" {
		bxClient.DryRun = true
		log.Printf("[BINGX_DRY_RUN=true] all write endpoints will log + return mock orderIds — no real orders sent")
	}
	aiProvider, providerName := ai.NewProvider()
	// If provider is Gemini, load any persisted model choice from disk.
	// The UI's /api/ai/model POST writes here after each admin change.
	const aiModelPath = "/opt/trading/ai_model.txt"
	if gc, ok := aiProvider.(*ai.GeminiClient); ok {
		gc.LoadPersistedModel(aiModelPath)
		log.Printf("[ai] gemini active model: %s", gc.CurrentModel())
	}
	log.Printf("[ai] provider=%s dry_run=%v", providerName, aiProvider.IsDryRun())
	if !aiProvider.IsDryRun() && ai.APIKeyForProvider(aiProvider) == "" {
		switch providerName {
		case "anthropic":
			log.Printf("[ai] ANTHROPIC_API_KEY not set — the AI copilot needs a key. Set the env var or enable ANTHROPIC_DRY_RUN=true.")
		default:
			log.Printf("[ai] GEMINI_API_KEY not set — the AI copilot will be off. Set the env var or enable GEMINI_DRY_RUN=true.")
		}
	}
	srv := &server{
		pages:          pages,
		dicts:          dicts,
		client:         bxClient,
		ai:             aiProvider,
		aiProviderName: providerName,
		aiModelPath:    aiModelPath,
	}
	srv.venues = venue.NewRegistry(instrumentsPath(), log.Printf)
	srv.venues.Register(bingxvenue.New(bxClient))
	// Taiwan listed stocks + ETFs, daily bars, view only (design §5, P4).
	srv.venues.Register(twsevenue.New(twseCacheDir()))
	srv.copilot = newCopilot(srv, aiProvider, bxClient)
	if srv.copilot.disabled != "" {
		log.Printf("[copilot] off: %s", srv.copilot.disabled)
	} else {
		log.Printf("[copilot] on: models %v", srv.copilot.chain.Models())
	}
	// The hub's only dependency is "give me a snapshot" — the same builder
	// /api/tickers serves, so both transports carry identical numbers.
	srv.hub = newTickerHub(func(ctx context.Context) any { return srv.buildTickers(ctx) })
	r.GET("/lang/:code", srv.handleLang)
	r.GET("/", srv.handleTodayPage)      // home = Today (symbols overview)
	r.GET("/today", srv.handleTodayPage) // kept for existing links/bookmarks
	r.GET("/api/today/positions", srv.handleAPITodayPositions)
	// Two-step (preview unless confirm=1); moves the LIVE stop, never the
	// journal's R baseline — see move_stop.go.
	r.POST("/api/trade/:id/move-stop", srv.handleMoveStop)
	r.POST("/api/trade/:id/move-tp", srv.handleMoveTP)
	r.POST("/api/trade/:id/add-tp", srv.handleAddTP)
	r.POST("/api/trade/:id/cancel-tp", srv.handleCancelTP)
	r.GET("/scan", srv.handleDashboard) // Scan moved off "/"
	r.GET("/journal", srv.handleJournalList)
	r.GET("/journal/new", srv.handleJournalNew)
	r.POST("/journal/open", srv.handleJournalOpen)
	r.GET("/journal/:id/close", srv.handleJournalCloseForm)
	r.POST("/journal/:id/close", srv.handleJournalClosePost)
	r.GET("/journal/:id/edit", srv.handleJournalEditForm)
	r.POST("/journal/:id/edit", srv.handleJournalEditPost)
	r.POST("/journal/:id/delete", srv.handleJournalDelete)
	r.POST("/journal/:id/unwind", srv.handleJournalUnwind)
	r.GET("/api/ai/model", srv.handleAIModelGet)
	// Copilot chat drawer (copilot.go). Read-only in P1.
	r.POST("/api/copilot/chat", srv.handleCopilotChat)
	r.GET("/api/copilot/status", srv.handleCopilotStatus)
	r.POST("/api/ai/model", srv.handleAIModelPost)
	r.GET("/validate", srv.handleValidateForm)
	r.POST("/validate", srv.handleValidatePost)
	// JSON APIs used by the /chart quick-action modal so validate +
	// record can happen inline without navigating away.
	r.POST("/api/chart/validate", srv.handleAPIChartValidate)
	r.POST("/api/chart/journal-open", srv.handleAPIChartJournalOpen)
	// Per-user layer/color preferences persisted server-side so a
	// fresh device (iPhone, incog window) inherits the same
	// most-used config instead of the DEFAULT_LAYERS baseline.
	r.GET("/api/chart/state", srv.handleAPIChartStateGet)
	r.POST("/api/chart/state", srv.handleAPIChartStatePost)
	r.POST("/api/chart/setup", srv.handleAPIChartSetupRecord)
	r.GET("/setups", srv.handleSetupsList)
	r.GET("/decisions", srv.handleDecisionsPage)
	r.GET("/api/decisions", srv.handleAPIDecisions)
	r.POST("/api/decisions", srv.handleAPIDecide)
	r.GET("/tips", srv.handleTipsPage)
	r.GET("/calendar", srv.handleCalendarPage)
	r.POST("/api/setups/refresh", srv.handleAPISetupsRefresh)
	r.POST("/setups/:id/skip", srv.handleSetupSkip)
	r.POST("/setups/:id/delete", srv.handleSetupDelete)
	r.GET("/chart", srv.handleChartPage)
	r.GET("/api/chart/data", srv.handleChartData)
	r.GET("/api/chart/bias", srv.handleChartBias)
	r.GET("/api/tw/fundamental", srv.handleTWFundamental)
	// Symbol catalog search + the server-side watchlist (watchlist.go).
	r.GET("/api/instruments", srv.handleInstruments)
	r.GET("/api/fit", srv.handleFitGet)
	r.POST("/api/fit", srv.handleFitPost)
	r.GET("/api/watchlist", srv.handleWatchlistGet)
	r.POST("/api/watchlist", srv.handleWatchlistPost)
	r.GET("/api/tickers", srv.handleTickers)
	r.GET("/api/stream/tickers", srv.handleStreamTickers)
	// The fan-out's counters (drop rate, websocket health) for curl. They were
	// a card on /ops; the faults among them are alerts now (alerts.go).
	r.GET("/api/stream/stats", func(c *gin.Context) { c.JSON(http.StatusOK, srv.hub.stats()) })
	r.GET("/ops", srv.handleOpsPage)
	r.GET("/ops/scan", srv.handleScanSetups)
	r.POST("/scan/record", srv.handleScanRecord)
	r.GET("/ops/verify", srv.handleVerifyExchange)
	// B2: attach a reduce-only stop/tp to a live position without SSH.
	// POST-only and two-step (preview unless confirm=1) — see protect_handler.go.
	r.POST("/ops/protect", srv.handleOpsProtect)
	r.POST("/ops/entry", srv.handleOpsEntry)
	r.POST("/ops/cancel", srv.handleOpsCancel)
	// Read-only fill history for reconciling the journal against the
	// exchange after a hand-closed trade. GET-only, signed GETs underneath.
	r.GET("/ops/fills", srv.handleOpsFills)
	r.GET("/ops/orders", srv.handleOpsOrders)
	// Read-only account equity. One signed GET; nothing mutable.
	r.GET("/ops/balance", srv.handleOpsBalance)
	r.GET("/ops/oi", srv.handleOpsOI)
	r.GET("/ops/autotrade", srv.handleOpsAutotrade)
	r.GET("/ops/services", srv.handleOpsServices)
	r.GET("/alerts", srv.handleAlertsPage)
	r.GET("/api/alerts", srv.handleAlertsAPI)
	r.POST("/api/alerts/ack", srv.handleAlertsAck)
	r.POST("/ops/ntfy", srv.handleOpsNtfy)
	r.GET("/ops/zones", srv.handleOpsZones)
	r.POST("/ops/zone-config", srv.handleOpsZoneConfig)
	r.GET("/ops/zone-logs", srv.handleOpsZoneLogs)
	// ── Kubernetes probes ──────────────────────────────────────────────
	//
	// /health is LIVENESS: "is this process still able to answer?" It must NOT
	// consult BingX, the hub, or anything else that can fail on its own. A
	// liveness probe that checks a dependency turns someone else's outage into
	// our own CrashLoopBackOff — restarting this pod cannot fix their service,
	// and every pod restarting at once is the worst thing to do while an
	// upstream is recovering.
	// Browsers ask for /favicon.ico on every page; answer "none" instead of
	// a 404 in every console.
	r.GET("/favicon.ico", func(c *gin.Context) { c.Status(http.StatusNoContent) })
	r.GET("/health", func(c *gin.Context) {
		c.String(http.StatusOK, "ok %s\n", time.Now().Format(time.RFC3339))
	})

	// /readyz is READINESS: "can I serve useful traffic right now?" Failing it
	// takes this pod out of the Service endpoints WITHOUT restarting it, so
	// traffic moves to a healthy replica and comes back when we recover. This
	// is the right place to look at dependencies.
	//
	// ⚠️ The hub is LAZY: subscribe() starts its loops on the first subscriber
	// and stops them when the last one leaves, so hub.Running means "someone is
	// watching the SSE stream right now", NOT "this service is healthy". Gating
	// readiness on it deadlocks:
	//
	//   no subscribers -> Running=false -> not ready -> kubelet sends no traffic
	//     -> no subscribers ever arrive -> never ready
	//
	// Readiness asks "CAN I serve?", not "am I serving?". A freshly started pod
	// with zero traffic is ready — it just has not been asked yet. So the
	// staleness check only applies while the hub is actually running: an idle
	// hub is a normal state, a running hub with old data is not.
	//
	// ⚠️ The status code is the whole contract — kubelet reads 2xx/3xx as pass
	// and everything else as fail. A 200 carrying {"ready": false} reads as
	// healthy.
	r.GET("/readyz", func(c *gin.Context) {
		s := srv.hub.stats()
		if s.Running && s.LastAgeSec >= 0 && s.LastAgeSec > readyMaxAgeSec {
			c.String(http.StatusServiceUnavailable,
				"not ready: hub running but last broadcast %ds ago (max %ds)\n",
				s.LastAgeSec, readyMaxAgeSec)
			return
		}
		c.String(http.StatusOK, "ready hub_running=%v last_age=%ds ws_up=%v live=%d/%d\n",
			s.Running, s.LastAgeSec, s.WSUp, s.WSLiveSyms, s.WSTotalSyms)
	})

	// Load the earnings-blackout calendar (F3) and hot-reload it every 10min so
	// the daily cron-written earnings.json is picked up without a restart. A
	// missing file just leaves the gate a no-op — never fatal.
	earnings.LoadDefaultAndWatch(context.Background(), earnings.Path(), 10*time.Minute, log.Printf)
	// Ad-hoc blackouts (a Fed speech announced days ahead) without a rebuild.
	// 1 minute, not 10 like earnings: an earnings date is known weeks out, but
	// the overlay exists precisely for something you are adding minutes before
	// it matters.
	macro.LoadOverlayAndWatch(context.Background(), macro.OverlayPath(), time.Minute, log.Printf)

	// Economic-data-release calendar (ForexFactory feed) — display layer for
	// /calendar, refreshed hourly. Never fatal: feed down = calendar minus this row.
	econcal.LoadAndWatch(context.Background(), time.Hour, log.Printf)

	// pprof, opt-in and on its OWN listener. The blank import above registers
	// the handlers on DefaultServeMux; Gin serves from its own router, so
	// nothing is exposed unless this block runs.
	//
	// Deliberately not mounted on the Gin port: /debug/pprof/heap dumps live
	// heap contents and /debug/pprof/goroutine?debug=2 dumps every goroutine
	// stack. On the VPS the Gin port is reachable by anything on the tailnet,
	// and there is no app-level auth in front of it.
	//
	//	PPROF_BIND=127.0.0.1:6060 make serve
	if addr := os.Getenv("PPROF_BIND"); addr != "" {
		go func() {
			log.Printf("pprof listening on %s", addr)
			// ReadHeaderTimeout: a bare ListenAndServe has no header timeout,
			// which is a slowloris hole even on localhost.
			srv := &http.Server{Addr: addr, ReadHeaderTimeout: 10 * time.Second}
			if err := srv.ListenAndServe(); err != nil {
				log.Printf("pprof: %v", err)
			}
		}()
	}

	// One place owns SIGTERM / SIGINT. ctx is cancelled on the first signal
	// and every long-running part below shuts down from it.
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()

	// gRPC MarketData, opt-in via GRPC_BIND and fed by the SAME hub the SSE
	// stream uses — see cmd/web/grpc.go and docs/grpc.md. Unset = no listener,
	// nothing changes.
	grpcDone := startGRPC(ctx, srv.hub)

	// In-app alerts: evaluates the rules every 15s and serves the bell.
	srv.startAlerts(ctx)

	// Symbol catalog (viewable.go): loads the disk mirror, then refreshes
	// from BingX now and every 24h. Read paths only; trading never reads it.
	go srv.venues.Run(ctx, 24*time.Hour)

	// Fill detection + auto TP1/stop/TP2 placement for journal trades, every
	// 30s whether or not a browser is open (see tradeSweepLoop).
	sweepDone := make(chan struct{})
	go func() {
		defer close(sweepDone)
		srv.tradeSweepLoop(ctx)
	}()

	// http.Server rather than r.Run: r.Run has no Shutdown, so SIGTERM used to
	// drop every in-flight request (a form submit mid order placement
	// included). No WriteTimeout: SSE responses are open-ended by design.
	httpSrv := &http.Server{
		Addr:              bind,
		Handler:           r,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}
	// Shutdown waits for handlers to return, and an SSE stream never returns
	// on its own. Closing the hub's subscribers ends them. Runs after the
	// listeners are closed, so no new stream can subscribe in between.
	httpSrv.RegisterOnShutdown(srv.hub.closeSubscribers)

	serveErr := make(chan error, 1)
	go func() { serveErr <- httpSrv.ListenAndServe() }()
	log.Printf("trading-bot-web listening on %s (Asia/Taipei)", bind)

	select {
	case err := <-serveErr:
		log.Fatalf("server: %v", err) // never started (port taken, bad address)
	case <-ctx.Done():
	}
	stop() // a second signal now kills the process the default way

	shutdown(httpSrv, sweepDone, grpcDone)
}

// httpShutdownGrace bounds the HTTP drain. compose's stop_grace_period (30s)
// must stay above this plus the gRPC grace (15s, which runs in parallel).
const httpShutdownGrace = 15 * time.Second

// shutdown drains HTTP, waits for an in-progress trade sweep and for gRPC,
// each bounded, then returns so main exits.
func shutdown(httpSrv *http.Server, sweepDone, grpcDone <-chan struct{}) {
	log.Printf("shutdown: signal received — draining (max %s)", httpShutdownGrace)
	ctx, cancel := context.WithTimeout(context.Background(), httpShutdownGrace)
	defer cancel()

	if err := httpSrv.Shutdown(ctx); err != nil {
		log.Printf("shutdown: http drain incomplete: %v — closing remaining connections", err)
		_ = httpSrv.Close()
	} else {
		log.Printf("shutdown: http drained")
	}
	waitFor(ctx, "trade sweep", sweepDone)
	waitFor(ctx, "grpc", grpcDone)
	log.Printf("shutdown: complete")
}

// waitFor waits for done or ctx, whichever comes first, and says which.
func waitFor(ctx context.Context, what string, done <-chan struct{}) {
	select {
	case <-done:
	case <-ctx.Done():
		log.Printf("shutdown: gave up waiting for %s: %v", what, ctx.Err())
	}
}

// requestLogger logs each request in a compact format compatible with
// journalctl filtering. Skips /static/* to keep the log readable.
func requestLogger() gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()
		c.Next()
		if len(c.Request.URL.Path) >= 8 && c.Request.URL.Path[:8] == "/static/" {
			return
		}
		log.Printf("%s %s %d %s", c.Request.Method, c.Request.URL.Path,
			c.Writer.Status(), time.Since(start))
		// Surface handler/render errors (gin appends template-execution failures to
		// c.Errors) — otherwise a template error silently truncates the page with a
		// 200 and no log line.
		for _, e := range c.Errors {
			log.Printf("  ⚠ %s %s: %v", c.Request.Method, c.Request.URL.Path, e.Err)
		}
	}
}
