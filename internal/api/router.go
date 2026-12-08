package api

import (
	"context"
	"log"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	chimw "github.com/go-chi/chi/v5/middleware"
	"github.com/go-chi/cors"
	"github.com/nextmap-io/as-stats/internal/api/handler"
	"github.com/nextmap-io/as-stats/internal/api/middleware"
	"github.com/nextmap-io/as-stats/internal/bgp"
	"github.com/nextmap-io/as-stats/internal/config"
	"github.com/nextmap-io/as-stats/internal/reports"
	"github.com/nextmap-io/as-stats/internal/store"
)

// NewRouter creates the API router with all endpoints. ctx bounds the
// background loops it starts (BGP expiry / reconciliation).
func NewRouter(ctx context.Context, s *store.ClickHouseStore, cfg *config.APIConfig, localIPFilter string, localPrefixes []string) http.Handler {
	r := chi.NewRouter()
	middleware.SetTrustedProxies(cfg.TrustedProxies)

	// Global middleware
	r.Use(chimw.RequestID)
	// NOTE: chimw.RealIP is intentionally NOT used. It was deprecated in
	// chi v5.3.0 because it rewrites r.RemoteAddr from X-Forwarded-For /
	// X-Real-IP / True-Client-IP unconditionally, which is spoofable
	// (GHSA-3fxj-6jh8-hvhx). The two places that need the client IP
	// (middleware.RateLimit and the /metrics CIDR guard) parse the
	// forwarded headers themselves, so RealIP was redundant here anyway.
	r.Use(chimw.Logger)
	r.Use(chimw.Recoverer)
	r.Use(chimw.Compress(5))
	r.Use(chimw.Timeout(120 * time.Second))

	// Security headers
	r.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("X-Content-Type-Options", "nosniff")
			w.Header().Set("X-Frame-Options", "DENY")
			w.Header().Set("Referrer-Policy", "strict-origin-when-cross-origin")
			w.Header().Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
			next.ServeHTTP(w, r)
		})
	})

	r.Use(cors.Handler(cors.Options{
		AllowedOrigins:   cfg.CORSOrigins,
		AllowedMethods:   []string{"GET", "POST", "PUT", "DELETE", "OPTIONS"},
		AllowedHeaders:   []string{"Authorization", "Content-Type", "X-CSRF-Token"},
		AllowCredentials: true,
		MaxAge:           300,
	}))

	h := handler.New(s)
	h.LocalIPFilter = localIPFilter
	h.LocalPrefixes = localPrefixes
	h.LocalAS = cfg.LocalAS
	h.FeatureFlowSearch = cfg.FeatureFlowSearch
	h.FeaturePortStats = cfg.FeaturePortStats
	h.FeatureAlerts = cfg.FeatureAlerts
	h.FeatureBGP = cfg.BGPEnabled
	h.FeatureReports = cfg.FeatureReports
	h.AuthEnabled = cfg.AuthEnabled

	// Report delivery service for the "send test report now" endpoint. Requires
	// SMTP config; loadSMTP already enforces SMTP_HOST/SMTP_FROM when the feature
	// is on, so a non-nil generator implies a usable sender.
	if cfg.FeatureReports {
		if gen, err := reports.NewGenerator(s, reports.WithExcludeAS(cfg.LocalAS)); err != nil {
			log.Printf("WARNING: report generator init failed: %v — test-send disabled", err)
		} else {
			h.ReportService = reports.NewService(s, gen, reports.NewSender(cfg.SMTP))
		}
	}

	// BGP blackhole service (BGP_ENABLED=true): validated settings, the
	// LOCAL_AS prefixes as default allow-list, its expiry / reconciliation
	// loop bound to ctx. Blocks are left in the daemon on shutdown; the next
	// start takes them over from bgp_blocks.
	if cfg.BGPEnabled {
		h.BGP = bgp.NewService(cfg.BGP.Options(s, s, localPrefixes, cfg.LocalAS))
		h.BGPAPIToken = cfg.BGPAPIToken
		go h.BGP.Run(ctx)
		st := h.BGP.Status(ctx, false)
		log.Printf("BGP blackholing enabled (dry_run=%v, allow-list: %d prefixes from %s, max %d active, %d auto-blocks/h)",
			st.DryRun, st.AllowedPrefixCount, st.AllowedSource, st.MaxActiveBlocks, st.AutoBlocksPerHour)
		if st.AllowedPrefixCount == 0 {
			log.Printf("WARNING: BGP blackholing has no allow-list (set BGP_ALLOWED_PREFIXES or LOCAL_AS): every block will be refused")
		}
	}
	sessions := middleware.NewSessionStore()
	// Read-only API token authenticator (Module G). The api_tokens table is
	// always created, so this is wired unconditionally; it is only consulted
	// from AuthMiddleware, which is applied only when AUTH_ENABLED=true.
	tokenAuth := middleware.NewAPITokenAuthenticator(s)

	// Prometheus metrics middleware (must be applied before routes so it
	// captures every request including /healthz and /metrics itself)
	r.Use(middleware.Prometheus())

	// Health check (no auth, no rate limit)
	r.Get("/healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	})

	// Prometheus metrics endpoint — outside /api/v1, optional IP/basic-auth guard
	r.Handle("/metrics", handler.MetricsHandler(
		cfg.PrometheusAllowCIDR,
		cfg.PrometheusUser,
		cfg.PrometheusPass,
	))

	// Collector → API auto-block (bgp.Client). Outside /api/v1: no session,
	// no CSRF cookie; the shared BGP_API_TOKEN is the only credential
	// (constant-time compare in the handler). Not proxied by the bundled
	// nginx. Registered only when BGP and the token are both configured.
	if cfg.BGPEnabled && cfg.BGPAPIToken != "" {
		r.With(middleware.RateLimit(5)).Post(bgp.InternalBlockPath, h.InternalAutoBlock)
	}

	// Auth endpoints (if OIDC enabled)
	if cfg.AuthEnabled {
		authH := handler.NewAuthHandler(cfg, sessions)
		r.Get("/auth/login", authH.Login)
		r.Get("/auth/callback", authH.Callback)
		r.Post("/auth/logout", authH.Logout)
	}

	// API v1
	r.Route("/api/v1", func(r chi.Router) {
		r.Use(middleware.RateLimit(100))

		// Apply auth middleware if enabled
		if cfg.AuthEnabled {
			r.Use(middleware.AuthMiddleware(cfg, sessions, tokenAuth))
		}

		// Every ClickHouse query of an API request is memory-capped, and the
		// routes that scan raw flows run a few at a time, so API reads cannot
		// starve the collector's inserts.
		if cfg.QueryMaxMemory > 0 {
			r.Use(middleware.QueryMemoryLimit(cfg.QueryMaxMemory))
		}
		heavy := middleware.Concurrency(cfg.HeavyQueryConcurrency, 10*time.Second)

		// CSRF must wrap the WHOLE API, not just the write-only groups.
		// setCSRFCookie only runs on a safe method that passes through a
		// CSRF-wrapped route; when it was mounted solely on groups containing
		// nothing but POST/PUT/DELETE (plus /admin, itself behind
		// RequireRole("admin")), a non-admin never received the as_stats_csrf
		// cookie and every alert ack/resolve was rejected with 403. Mounted here,
		// any GET issues the cookie and every write still validates it.
		r.Use(middleware.CSRF())

		// Audit log middleware: records sensitive actions (only if alerts/audit
		// features are available, since audit_log table is part of that migration)
		if cfg.FeatureAlerts || cfg.FeatureFlowSearch {
			r.Use(middleware.Audit(s, middleware.DefaultAuditActions()))
		}

		// Auth info
		authH := handler.NewAuthHandler(cfg, sessions)
		r.Get("/auth/me", authH.Me)

		// Feature discovery (always available, no cache)
		r.Get("/features", h.Features)

		// Per-AS IPv4 / IPv6 series of the top 50: identity-free like the
		// group below, 30 s too, but its response (~6–8 MiB of JSON over
		// 24 h / 7 d) is above the 4 MiB default entry cap.
		r.With(middleware.CacheWithEntryLimit(30*time.Second, 32<<20)).
			Get("/top/as/traffic/ip-version", h.TopASTrafficByIPVersion)

		// Cached read routes (30s TTL)
		r.Group(func(r chi.Router) {
			r.Use(middleware.Cache(30 * time.Second))
			r.Get("/overview", h.Overview)
			r.Get("/top/as", h.TopAS)
			r.Get("/top/as/traffic", h.TopASTraffic)
			r.Get("/top/ip", h.TopIP)
			r.Get("/top/prefix", h.TopPrefix)
			r.Get("/top/country", h.TopCountry)
			r.Get("/links", h.Links)
			r.Get("/links/traffic", h.LinksTraffic)
			r.Get("/links/capacity", h.LinksCapacity)

			// Traffic heatmap (U8) — 7×24 day-of-week × hour-of-day grid.
			r.Get("/traffic/heatmap", h.TrafficHeatmap)

			// Comparison — movers / talkers (Module D). Always available;
			// port dimension is gated inside the handler on FEATURE_PORT_STATS.
			r.Get("/changes/movers", h.Movers)
			r.Get("/changes/talkers", h.Talkers)

			// Status: the windowed Status page and the cheap live probe that
			// every page polls for the header dot. Neither depends on the
			// caller's identity.
			r.Get("/status", h.Status)
			r.Get("/status/live", h.StatusLive)

			// AS / IP / link detail. Keyed by URI like the rest of the
			// group: none of these handlers reads the caller's identity, and
			// they are the heaviest pages (flows_raw scans, 5–8 queries).
			r.Get("/as/{asn}", h.ASDetail)
			r.With(heavy).Get("/as/{asn}/peers", h.ASPeers)
			r.Get("/as/{asn}/ips", h.ASTopIPs)
			r.Get("/ip/{ip}", h.IPDetail)
			r.Get("/link/{tag}", h.LinkDetail)
			r.Get("/link/{tag}/load-curve", h.LinkLoadCurve)

			// Port stats (gated by FEATURE_PORT_STATS)
			if cfg.FeaturePortStats {
				r.Get("/top/protocol", h.TopProtocols)
				r.Get("/top/port", h.TopPortsHandler)
			}
		})

		// Flow search (gated by FEATURE_FLOW_SEARCH, not cached)
		if cfg.FeatureFlowSearch {
			r.With(heavy).Get("/flows/search", h.FlowSearch)
			r.With(heavy).Get("/flows/timeseries", h.FlowTimeSeries)
			// Conversations explorer (F3) — bidirectional top talkers.
			r.With(heavy).Get("/conversations", h.Conversations)
		}

		// Alerts (gated by FEATURE_ALERTS)
		if cfg.FeatureAlerts {
			r.Get("/alerts", h.ListAlerts)
			r.Get("/alerts/summary", h.AlertsSummary)
			// Live threats — pre-trigger view of top destinations vs. rules
			r.Get("/threats/live", h.LiveThreats)
			// Anomaly explainability — decompose a link's window into top
			// contributing ASes / source IPs / dst ports (Module E).
			r.With(heavy).Get("/anomaly/explain", h.AnomalyExplain)
			// Alert actions: CSRF is applied API-wide; admin role only for block.
			r.Group(func(r chi.Router) {
				r.Post("/alerts/{id}/ack", h.AcknowledgeAlert)
				r.Post("/alerts/{id}/resolve", h.ResolveAlert)
				// Block action requires admin role
				r.Group(func(r chi.Router) {
					if cfg.AuthEnabled {
						r.Use(middleware.RequireRole("admin"))
					}
					r.Post("/alerts/{id}/block", h.BlockAlertBGP)
				})
			})
		}

		// BGP blackhole management. Reads for every authenticated user,
		// writes admin-only (CSRF is applied API-wide above).
		if cfg.BGPEnabled {
			r.Get("/bgp/status", h.BGPStatus)
			r.Get("/bgp/blocks", h.ListBGPBlocks)
			r.Get("/bgp/blocks/history", h.ListBGPBlockHistory)
			r.Group(func(r chi.Router) {
				if cfg.AuthEnabled {
					r.Use(middleware.RequireRole("admin"))
				}
				r.Post("/bgp/blocks", h.CreateBGPBlock)
				r.Delete("/bgp/blocks/{ip}", h.DeleteBGPBlock)
			})
		}

		// DNS
		r.Get("/dns/ptr", h.DNSPtr)

		// Search
		r.Get("/search", h.Search)

		// Read-only admin endpoint accessible to all authenticated users
		// (UI shows link config in dropdowns, etc.). Webhook URLs and audit
		// log are admin-only — see the role-gated group below.
		r.Get("/admin/links", h.LinksAdmin)

		// All other /admin endpoints require admin role when auth is enabled.
		// Both reads and writes are gated to prevent enumeration of webhook
		// URLs, alert rules, and audit log entries by non-admin users.
		r.Route("/admin", func(r chi.Router) {
			if cfg.AuthEnabled {
				r.Use(middleware.RequireRole("admin"))
			}

			// Reads
			// Note: GET /admin/links is registered OUTSIDE this group
			// (line above) because v1.1.1 opened it to all authenticated
			// users, not just admins.

			// Storage & retention observability (core — always available).
			r.Get("/storage", h.StorageStatus)

			// Read-only API tokens (core — always available).
			r.Get("/tokens", h.ListTokens)

			if cfg.FeatureAlerts {
				r.Get("/rules", h.ListRules)
				r.Get("/webhooks", h.ListWebhooks)
				r.Get("/hostgroups", h.ListHostgroups)
				r.Get("/audit", h.ListAuditLog)
			}

			// Scheduled reports (gated by FEATURE_REPORTS).
			if cfg.FeatureReports {
				r.Get("/reports", h.ListReports)
			}

			// Writes
			r.Post("/links", h.LinkCreate)
			r.Delete("/links/{tag}", h.LinkDelete)

			// Retention policy edit (core — always available).
			r.Put("/retention/{table}", h.SetRetention)

			// API token mint / revoke (core — always available).
			r.Post("/tokens", h.CreateToken)
			r.Delete("/tokens/{id}", h.RevokeToken)

			if cfg.FeatureAlerts {
				r.Post("/rules", h.CreateRule)
				r.Put("/rules/{id}", h.UpdateRule)
				r.Delete("/rules/{id}", h.DeleteRule)
				r.Post("/webhooks", h.CreateWebhook)
				r.Put("/webhooks/{id}", h.UpdateWebhook)
				r.Delete("/webhooks/{id}", h.DeleteWebhook)
				r.Post("/hostgroups", h.CreateHostgroup)
				r.Put("/hostgroups/{id}", h.UpdateHostgroup)
				r.Delete("/hostgroups/{id}", h.DeleteHostgroup)
			}

			if cfg.FeatureReports {
				r.Post("/reports", h.CreateReport)
				r.Put("/reports/{id}", h.UpdateReport)
				r.Delete("/reports/{id}", h.DeleteReport)
				r.Post("/reports/{id}/test", h.TestReport)
			}
		})
	})

	return r
}
