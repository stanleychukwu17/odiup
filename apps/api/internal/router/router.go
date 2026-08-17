package router

import (
	"errors"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"

	// _ "odiup/api/docs"
	"odiup/api/internal/config"
	"odiup/api/internal/db/queries"
	"odiup/api/internal/logger"
	apimiddleware "odiup/api/internal/middleware"
	"odiup/api/internal/utils"
	"odiup/api/internal/worker"

	"odiup/api/internal/handler"
	authhandler "odiup/api/internal/handler/auth"
	fileshandler "odiup/api/internal/handler/files"

	auditservice "odiup/api/internal/service/audit"
	authservice "odiup/api/internal/service/auth"
	bodiesservice "odiup/api/internal/service/bodies"
	filesservice "odiup/api/internal/service/files"
	r2service "odiup/api/internal/service/r2"
	usersservice "odiup/api/internal/service/users"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/redis/go-redis/v9"
	httpSwagger "github.com/swaggo/http-swagger"
)

// New creates and returns a configured Chi router.
func New(cfg *config.Config, pool *pgxpool.Pool, rdb *redis.Client, distributor worker.TaskDistributor) http.Handler {
	mainRouter := chi.NewRouter()

	// Initialize dependencies
	q := queries.New(pool)

	var jwtSecret string
	var accessExp, refreshExp time.Duration
	if cfg != nil {
		jwtSecret = cfg.JWTSecret
		accessExp = cfg.JWTAccessExpiration
		refreshExp = cfg.JWTRefreshExpiration
	}

	// services
	utilsInstance := utils.NewUtils(pool)
	auditService := auditservice.NewAuditService(q)
	bodiesService := bodiesservice.NewBodiesService(q, rdb)
	usersService := usersservice.NewUsersService(q, rdb, bodiesService)
	authService := authservice.NewAuthService(q, rdb, usersService, bodiesService, jwtSecret, accessExp, refreshExp)
	filesService := filesservice.NewFilesService(q)

	// handlers
	authHandler := authhandler.NewHandler(authService, usersService, filesService, utilsInstance)

	// Initialize the R2 service
	var r2Svc *r2service.R2Service
	var r2Err error
	if cfg != nil {
		r2Svc, r2Err = r2service.New(r2service.Config{
			AccountID:       cfg.R2.AccountID,
			AccessKeyID:     cfg.R2.AccessKeyID,
			SecretAccessKey: cfg.R2.SecretAccessKey,
			BucketName:      cfg.R2.BucketName,
			PublicURL:       cfg.R2.PublicURL,
			ZoneID:          cfg.R2.ZoneID,
			APIToken:        cfg.R2.APIToken,
		})
	} else {
		r2Err = errors.New("no config provided")
	}
	if r2Err != nil {
		slog.Warn("R2 service not configured", "reason", r2Err)
	}

	// Core middleware
	mainRouter.Use(corsMiddleware)       // Handles Cross-Origin Resource Sharing
	mainRouter.Use(middleware.RequestID) // Injects a unique request ID into the context
	// mainRouter.Use(middleware.RealIP)                  // Sets the real IP address from proxy headers (e.g. X-Forwarded-For)
	mainRouter.Use(requestLoggerMiddleware)            // Logs the start and end time of each HTTP request
	mainRouter.Use(apimiddleware.PrometheusMiddleware) // Tracks metrics for Prometheus (request duration, counts)
	mainRouter.Use(middleware.Recoverer)               // Recovers from panics without crashing the entire server

	// Swagger documentation (Dev only)
	if os.Getenv("ENV") != "production" {
		mainRouter.Get("/api/v1/swagger/*", httpSwagger.Handler(
			httpSwagger.URL("/api/v1/swagger/doc.json"),
		))
	}

	// API v1 routes
	mainRouter.Get(utils.ApiUrls.Root, handler.Root)         // Root endpoint
	mainRouter.Get(utils.ApiUrls.Health, handler.Health)     // Health check
	mainRouter.Get("/metrics", promhttp.Handler().ServeHTTP) // Prometheus metrics

	// for auths
	mainRouter.Post("/api/v1/auth/signup", authHandler.Signup) // Basic signup endpoint
	// mainRouter.Post(utils.ApiUrls.Auth.SendSignupEmailOTP, authHandler.SendSignupEmailOTP)            // Send email OTP
	// mainRouter.Post(utils.ApiUrls.Auth.VerifySignupEmailOTP, authHandler.VerifySignupEmailOTP)        // Verify email OTP
	// mainRouter.Post("/api/v1/auth/forgot-password/email-otp", authHandler.SendForgotPasswordEmailOTP) // Send forgot-password OTP
	// mainRouter.Post(utils.ApiUrls.Auth.CheckNin, authHandler.CheckNin)                                // Check NIN endpoint
	// mainRouter.Post(utils.ApiUrls.Auth.CheckUsername, authHandler.CheckUsername)                      // Check Username endpoint
	// mainRouter.Post(utils.ApiUrls.Auth.CheckReferralCode, authHandler.CheckReferralCode)              // Check Referral Code endpoint
	// mainRouter.Post(utils.ApiUrls.Auth.Login, authHandler.Login)                                      // Login endpoint
	// mainRouter.Post(utils.ApiUrls.Auth.Logout, authHandler.Logout)                                    // Logout endpoint
	// mainRouter.Post(utils.ApiUrls.Auth.Refresh, authHandler.Refresh)                                  // Refresh token endpoint
	// mainRouter.Post(utils.ApiUrls.Auth.ChangePasswordByEmail, authHandler.ChangePasswordByEmail)      // Change password by email endpoint
	// mainRouter.Post(utils.ApiUrls.Auth.AdminLogin, authHandler.AdminLogin)                            // Admin login endpoint
	// mainRouter.Post(utils.ApiUrls.Auth.SuperAdmin, usersHandler.MakeUserSuperAdmin)                   // Make superAdmin endpoint

	var filesHandler *fileshandler.Handler
	if r2Svc != nil {
		filesHandler = fileshandler.NewHandler(q, r2Svc, rdb, utilsInstance, usersService, auditService)
	}

	// Admin protected routes
	mainRouter.Group(func(r chi.Router) {
		jwtSecret := ""
		if cfg != nil {
			jwtSecret = cfg.JWTSecret
		}
		r.Use(apimiddleware.AuthMiddleware(jwtSecret))
		r.Use(apimiddleware.RequireRole("admin", "super_admin"))

		r.Get("/api/v1/admin/dashboard", func(w http.ResponseWriter, r *http.Request) {
			utilsInstance.RespondSuccess(w, http.StatusOK, "Welcome to the Admin Dashboard!", nil)
		})

	})

	// Auth-only routes (any authenticated user, regardless of role)
	mainRouter.Group(func(r chi.Router) {
		jwtSecret := ""
		if cfg != nil {
			jwtSecret = cfg.JWTSecret
		}
		r.Use(apimiddleware.AuthMiddleware(jwtSecret))

		// any logged-in user can request an upload URL and confirm their upload
		r.Post("/api/v1/files/upload-url", fileRoute(utilsInstance, filesHandler, func(h *fileshandler.Handler) http.HandlerFunc { return h.GenerateUploadURL }))
		r.Post("/api/v1/files/{id}/confirm", fileRoute(utilsInstance, filesHandler, func(h *fileshandler.Handler) http.HandlerFunc { return h.ConfirmUpload }))
	})

	return mainRouter
}

// fileRoute returns an http.HandlerFunc that is nil-safe: when the files handler
// is not initialized (i.e. R2 credentials are absent) it responds with 503.
func fileRoute(
	u *utils.Utils,
	h *fileshandler.Handler,
	picker func(*fileshandler.Handler) http.HandlerFunc,
) http.HandlerFunc {
	if h == nil {
		return func(w http.ResponseWriter, r *http.Request) {
			u.RespondError(w, http.StatusServiceUnavailable, "File storage is not configured")
		}
	}
	return picker(h)
}

// corsMiddleware handles Cross-Origin Resource Sharing with credentials support
func corsMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Configure allowed origins (add more as needed)
		// allowedOrigins := map[string]bool{
		// 	"https://odiup.com":       true,
		// 	"https://www.odiup.com":   true,
		// 	"https://admin.odiup.com": true,
		// 	"http://localhost:3001":     true,
		// }

		// Set dynamic allowed origin based on request origin
		origin := r.Header.Get("Origin")
		if origin != "" {
			w.Header().Set("Access-Control-Allow-Origin", origin)
		} else {
			w.Header().Set("Access-Control-Allow-Origin", "*")
		}

		// Always include Vary: Origin header when using a dynamic origin
		// This prevents caching and ensures the correct origin is used
		w.Header().Set("Vary", "Origin")

		// set access control allow credentials
		w.Header().Set("Access-Control-Allow-Credentials", "true")

		// Set allowed methods
		w.Header().Set(
			"Access-Control-Allow-Methods",
			strings.Join([]string{http.MethodOptions, http.MethodPost, http.MethodGet, http.MethodPut, http.MethodDelete}, ", "),
		)

		// Set allowed headers
		w.Header().Set("Access-Control-Allow-Headers", "Accept, Content-Type, Content-Length, Accept-Encoding, X-CSRF-Token, Authorization, Cookie")

		// Handle preflight requests
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}

		// Call the next handler in the chain
		next.ServeHTTP(w, r)
	})
}

// requestLoggerMiddleware injects a request-scoped logger into the context
// and logs the start and end of HTTP requests.
func requestLoggerMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqID := middleware.GetReqID(r.Context())
		if reqID == "" {
			reqID = "unknown"
		}

		// Create a child logger with the request_id
		log := slog.Default().With("request_id", reqID, "component", logger.ComponentRouter)

		// Inject into context
		ctx := logger.WithContext(r.Context(), log)

		// Injects the http remote ip address and user agent to the context
		// these metadata will be used for auditing purposes
		ctx = auditservice.WithRequestMetadata(ctx, r.RemoteAddr, r.UserAgent())

		// updates the request to use the currently updated context with all the information attached
		// we attached the logger and the audit metadata to the context
		r = r.WithContext(ctx)

		// We need to wrap the response writer to get the status code
		ww := middleware.NewWrapResponseWriter(w, r.ProtoMajor)

		start := time.Now()

		defer func() {
			log.Info(logger.EventHTTPRequest,
				"method", r.Method,
				"path", r.URL.Path,
				"status", ww.Status(),
				"duration", time.Since(start).String(),
				"ip", r.RemoteAddr,
			)
		}()

		next.ServeHTTP(ww, r)
	})
}
