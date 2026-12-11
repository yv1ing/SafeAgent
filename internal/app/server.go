package app

import (
	"context"
	"io/fs"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/yv1ing/SafeAgent/internal/capability"
	"github.com/yv1ing/SafeAgent/internal/llm/provider"
	"github.com/yv1ing/SafeAgent/internal/pipeline"
	"github.com/yv1ing/SafeAgent/internal/platform/config"
	"github.com/yv1ing/SafeAgent/internal/platform/limit"
	"github.com/yv1ing/SafeAgent/internal/platform/routing"
	serviceconsole "github.com/yv1ing/SafeAgent/internal/service/console"
	"github.com/yv1ing/SafeAgent/internal/service/control"
	"github.com/yv1ing/SafeAgent/internal/service/guard"
	"github.com/yv1ing/SafeAgent/internal/storage/repository"
	"github.com/yv1ing/SafeAgent/internal/transport/console"
	"github.com/yv1ing/SafeAgent/internal/transport/gateway"
)

func assemble(configuration config.Config, database *repository.Store, providers *provider.Registry) *gin.Engine {
	selector := routing.NewSelector(routing.NewBreakers(nil), routing.NewKeyPool(nil), routing.NewSticky(nil), configuration.MaxAttempts)
	settings := pipeline.Settings{
		MaxRequestBytes:  configuration.MaxRequestBytes,
		MaxResponseBytes: configuration.MaxResponseBytes,
		MaxStreamBytes:   configuration.MaxStreamBytes,
		StreamIdle:       time.Duration(configuration.StreamIdleSeconds) * time.Second,
		Keepalive:        15 * time.Second,
		ToolHoldBytes:    configuration.ToolHoldBytes,
		MaxAttempts:      configuration.MaxAttempts,
		AutoApproveTools: configuration.LabAutoApprove,
	}
	controlService := control.New(database, providers, selector)
	guardService := guard.New(database)
	online := pipeline.New(database, database.EncryptionKey, pipeline.Options{
		Settings: settings, Providers: providers, Selector: selector, Limiter: limit.New(nil),
		Veto: guardService, Issuer: capability.NewIssuer(database.Signer),
	})
	calls := serviceconsole.NewCallService(database)
	taskService := serviceconsole.NewTaskService(database)
	agentService := serviceconsole.NewAgentService(database)
	services := console.Services{
		Account:    serviceconsole.NewAccountService(database),
		Project:    serviceconsole.NewProjectService(database),
		Control:    controlService,
		Key:        serviceconsole.NewKeyService(database),
		Rule:       serviceconsole.NewRuleService(database),
		Calls:      calls,
		Stats:      serviceconsole.NewStatsService(database, selector),
		Operations: serviceconsole.NewOperationService(database),
		Guard:      guardService,
		Policy:     serviceconsole.NewPolicyService(database),
		Approval:   serviceconsole.NewApprovalService(database),
		Monitor:    serviceconsole.NewMonitorService(database),
		Task:       taskService,
		Agent:      agentService,
		Redaction:  serviceconsole.NewRedactionService(database),
	}

	router := gin.New()
	router.ContextWithFallback = true
	_ = router.SetTrustedProxies(configuration.TrustedProxies)
	router.Use(requestID, securityHeaders, recoverPanic)
	gateway.NewHandler(online, settings).Register(router)
	console.New(services, console.Options{SecureCookies: configuration.SecureCookies, PublicOrigin: configuration.PublicOrigin}).Register(router)
	router.GET("/health", health(database))
	return router
}

func NewServer(configuration config.Config, database *repository.Store, providers *provider.Registry, frontend fs.FS) *http.Server {
	gin.SetMode(gin.ReleaseMode)
	router := assemble(configuration, database, providers)
	serveFrontend(router, frontend)
	return &http.Server{
		Addr:              configuration.Listen,
		Handler:           router,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		IdleTimeout:       90 * time.Second,
		MaxHeaderBytes:    64 << 10,
	}
}

func health(database *repository.Store) gin.HandlerFunc {
	return func(ctx *gin.Context) {
		check, cancel := context.WithTimeout(ctx.Request.Context(), time.Second)
		defer cancel()
		if err := database.Ping(check); err != nil {
			ctx.JSON(http.StatusServiceUnavailable, gin.H{"status": "unavailable"})
			return
		}
		ctx.JSON(http.StatusOK, gin.H{"status": "ok"})
	}
}

func securityHeaders(ctx *gin.Context) {
	ctx.Header("X-Content-Type-Options", "nosniff")
	ctx.Header("Referrer-Policy", "no-referrer")
	ctx.Header("X-Frame-Options", "DENY")
	ctx.Next()
}

func recoverPanic(ctx *gin.Context) {
	defer func() {
		if recovered := recover(); recovered != nil {
			slog.Error("request panic", "method", ctx.Request.Method, "path", ctx.Request.URL.Path, "request_id", RequestID(ctx.Request.Context()))
			ctx.AbortWithStatus(http.StatusInternalServerError)
		}
	}()
	ctx.Next()
}
func serveFrontend(router *gin.Engine, frontend fs.FS) {
	files := http.FileServer(http.FS(frontend))
	router.NoRoute(func(ctx *gin.Context) {
		path := ctx.Request.URL.Path
		// Every unknown API route is an API 404, never the SPA shell: a client that mistypes a path
		// or method must not receive HTML with a 200.
		if path == "/console/api" || strings.HasPrefix(path, "/console/api/") {
			ctx.Header("Content-Type", "application/json")
			ctx.JSON(http.StatusNotFound, gin.H{"code": "not_found", "message": "the endpoint does not exist"})
			return
		}
		if ctx.Request.Method != http.MethodGet || !strings.HasPrefix(path, "/console") {
			ctx.Status(http.StatusNotFound)
			return
		}
		ctx.Header("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; connect-src 'self'; frame-ancestors 'none'; base-uri 'self'; form-action 'self'")
		if ctx.Request.URL.Path == "/console" {
			ctx.Redirect(http.StatusTemporaryRedirect, "/console/")
			return
		}
		asset := strings.TrimPrefix(ctx.Request.URL.Path, "/console/")
		if asset == "" || !strings.Contains(asset, ".") {
			ctx.Request.URL.Path = "/"
		} else {
			ctx.Request.URL.Path = "/" + asset
		}
		files.ServeHTTP(ctx.Writer, ctx.Request)
	})
}
