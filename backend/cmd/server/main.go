package main

import (
	"context"
	"errors"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	apidoc "techguild-backend/apidoc"
	razorpay "techguild-backend/integrations/razorpay"
	authctl "techguild-backend/modules/auth/controller"
	authrt "techguild-backend/modules/auth/routes"
	guildhallrt "techguild-backend/modules/guildhall/routes"
	helpctl "techguild-backend/modules/helpandsupport/controller"
	helpandsupportrt "techguild-backend/modules/helpandsupport/routes"
	kycctl "techguild-backend/modules/kyc/controller"
	kycjobs "techguild-backend/modules/kyc/jobs"
	kycrepo "techguild-backend/modules/kyc/repository"
	kycrt "techguild-backend/modules/kyc/routes"
	kycsvc "techguild-backend/modules/kyc/service"
	partyrt "techguild-backend/modules/party/routes"
	paymentsctl "techguild-backend/modules/payments/controller"
	paymentsjobs "techguild-backend/modules/payments/jobs"
	paymentsrepo "techguild-backend/modules/payments/repository"
	paymentsrt "techguild-backend/modules/payments/routes"
	paymentssvc "techguild-backend/modules/payments/service"
	profilectl "techguild-backend/modules/profile/controller"
	profilert "techguild-backend/modules/profile/routes"
	questboardctl "techguild-backend/modules/questboard/controller"
	questboardrt "techguild-backend/modules/questboard/routes"
	taskmanagementrt "techguild-backend/modules/taskmanagement/routes"
	walletctl "techguild-backend/modules/wallet/controller"
	walletjobs "techguild-backend/modules/wallet/jobs"
	walletrepo "techguild-backend/modules/wallet/repository"
	walletrt "techguild-backend/modules/wallet/routes"
	walletsvc "techguild-backend/modules/wallet/service"
	"time"

	chatconfig "techguild-chat/config"
	chatctl "techguild-chat/controllers"
	chatjobs "techguild-chat/jobs"
	chatroutes "techguild-chat/routes"
	chatsvc "techguild-chat/services"

	"github.com/danielgtaylor/huma/v2/adapters/humagin"
	"github.com/gin-gonic/gin"

	"techguild-backend/config"
	"techguild-backend/database/migration"
	"techguild-backend/database/postgres"
	"techguild-backend/jobs"
	"techguild-backend/middleware"
	"techguild-backend/utils"
)

func main() {
	logger := utils.InitLogger()

	cfg, err := config.LoadConfig()
	if err != nil {
		// log.Fatal(err)
		logger.Error("Failed to load config : ", "error", err)
		return
	}

	// signal notify context
	signalCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	postgres.ConnectDatabase(cfg)

	migration.Migrate()

	jobs.StartCleanupJob()

	stopChatCleanup := chatjobs.StartChatCleanupJob(postgres.DB)
	defer stopChatCleanup()

	ipResolver, err := utils.NewIPResolver(cfg.TrustedProxies)
	if err != nil {
		logger.Error("IP resolver initialization failed", "error", err)
		os.Exit(1)
	}

	// it gives a clean router
	router := gin.New()

	router.Use(middleware.RequestID())
	router.Use(gin.Recovery())
	router.Use(middleware.CORS(cfg))

	// SEC-201: Trusted client IP resolution
	router.Use(middleware.ResolveClientIP(ipResolver))

	router.Use(middleware.TokenBucketMiddleware(
		middleware.TokenBucketConfig{
			Pepper:   []byte(cfg.RateLimitIPPepper),
			Resolver: ipResolver,
			Routes:   middleware.RateLimitRoutes(),
		},
	))
	// SEC-203: Protect Postman collection and local upload assets.
	router.Use(middleware.ProtectedAssetsAuthGin())

	router.Static("/uploads", "./uploads")

	router.HEAD("/", func(c *gin.Context) {
		c.Status(http.StatusOK)
	})

	router.GET("/", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"message": "TechGuild API is running"})
	})

	router.GET("/health", func(c *gin.Context) {
		logger := middleware.LoggerFromContext(c.Request.Context())
		logger.Info("Health endpoint called")
		c.JSON(http.StatusOK, gin.H{"status": "ok"})
	})

	apiConfig := apidoc.APIConfig()

	api := humagin.New(router, apiConfig)
	api.UseMiddleware(middleware.DocsAuthMiddlewareHuma(api))

	router.GET("/postman.json", func(c *gin.Context) {
		data, err := utils.PostmanCollection(api)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to build Postman collection: " + err.Error()})
			return
		}
		c.Data(http.StatusOK, "application/json", data)
	})

	// --------------------------------------------------
	// Payment Provider (selected via PAYMENT_PROVIDER env)
	// --------------------------------------------------

	paymentProvider := buildPaymentProvider(cfg)

	// --------------------------------------------------
	// Payment & Payout services
	// --------------------------------------------------

	paymentMethodService := paymentssvc.NewPaymentMethodService(cfg, paymentProvider)
	payoutMethodService := walletsvc.NewPayoutMethodService(cfg, paymentProvider)

	paymentMethodController := paymentsctl.NewPaymentMethodController(paymentMethodService)
	payoutMethodController := walletctl.NewPayoutMethodController(payoutMethodService)
	//1. Initialize Service (Assuming redisClient is available)
	verificationService := kycsvc.NewVerificationService(postgres.RedisDB)

	// ---- Phase 3: Go owns routing; Python only writes ML evidence ----
	// Attach the env-loaded policy (shadow mode / rollout cohort /
	// thresholds) and start the router cron. LoadConfig logs the
	// shadow-mode assertion (LogKYCShadowModeAssertion) for the operator.
	verificationService.SetKYCPolicy(cfg.KYCPolicy)

	// ---- Phase 4: KYC submit rate limiting ----
	attemptsRepo := kycrepo.NewAttemptsRepository()
	if err := verificationService.SetRateLimiter(attemptsRepo, ipResolver, cfg.KYCIPPepper); err != nil {
		// log.Fatalf("KYC rate limiter init: %v", err)
		logger.Error("KYC rate limiter initialization failed", "error", err)
		os.Exit(1)
	}

	kycjobs.StartKYCRouter(signalCtx, verificationService, cfg.RouterIntervalSeconds, 50)

	// KYC-104: re-enqueue records whose Redis publish never confirmed (e.g.
	// Redis was down at submit). Runs before the 24h stale-ML escalator so a
	// retried record is processed instead of being sent to manual review.
	kycjobs.StartMLQueueRecovery(context.Background(), verificationService)

	// --------------------------------------------------
	// Quest Milestone flow
	// --------------------------------------------------

	questMilestoneController := questboardctl.NewQuestMilestoneController(cfg)
	milestoneFundingService := paymentssvc.NewMilestoneFundingService(cfg, paymentProvider)
	milestoneFundingController := paymentsctl.NewMilestoneFundingControllerFromService(milestoneFundingService)
	milestoneReleaseController := paymentsctl.NewMilestoneReleaseController(cfg, paymentProvider)

	paymentsjobs.StartReconciliationJob(cfg, milestoneFundingService)

	// PAY-001: withdrawals whose provider outcome is unknown (timeout/5xx) are
	// parked in reconciliation_required and resolved here by provider lookup.
	walletjobs.StartPayoutReconciliationJob(paymentProvider, cfg.ReconciliationIntervalSeconds)

	// KYC stale-pending escalator cron (manual review only; never auto-approves)
	kycjobs.StartStalePendingEscalator(verificationService)

	// KYC document retention cron (DPDP Act): deletes document images for
	// approved/rejected records after KYCDocRetentionDays. Pending and
	// under_review records are never touched — admins need them to review.
	go kycjobs.StartKYCDocumentCleanup(signalCtx, cfg.KYCDocRetentionDays)

	// --------------------------------------------------
	// Wallet + Withdrawal + Refund
	// --------------------------------------------------

	walletController := walletctl.NewWalletController(cfg)
	walletWithdrawalController := walletctl.NewWalletWithdrawalController(cfg, paymentProvider)
	refundController := paymentsctl.NewRefundController(cfg, paymentProvider)
	questController := questboardctl.NewQuestController(cfg, paymentProvider)

	// --------------------------------------------------
	// Webhook infrastructure
	// --------------------------------------------------

	webhookEventRepo := paymentsrepo.NewPaymentWebhookEventRepository()
	payoutMethodRepoForWebhook := walletrepo.NewPayoutMethodRepository()
	webhookService := paymentssvc.NewWebhookService(
		webhookEventRepo,
		payoutMethodRepoForWebhook,
		milestoneFundingService,
	)

	if cfg.RazorpayWebhookSecret != "" {
		webhookService.RegisterVerifier(
			razorpay.NewRazorpayWebhookVerifier(cfg.RazorpayWebhookSecret),
		)
	}

	webhookController := paymentsctl.NewWebhookController(webhookService)

	// --------------------------------------------------
	// ChatSystem (techguild-chat) — real-time communication
	// --------------------------------------------------

	chatCfg, err := chatconfig.LoadConfig()
	if err != nil {
		// log.Fatal(err)
		logger.Error("Failed to load chat config", "error", err)
		return
	}

	centrifugoService := chatsvc.NewCentrifugoService(chatCfg, postgres.DB)
	channelService := chatsvc.NewChannelService(postgres.DB, centrifugoService)
	messageService := chatsvc.NewMessageService(postgres.DB, centrifugoService)
	fileService := chatsvc.NewFileService(chatCfg, postgres.DB, centrifugoService)
	reactionService := chatsvc.NewReactionService(postgres.DB, centrifugoService)
	pinService := chatsvc.NewPinService(postgres.DB, centrifugoService)
	searchService := chatsvc.NewSearchService(postgres.DB)

	channelController := chatctl.NewChannelController(channelService)
	temporaryChannelController := chatctl.NewTemporaryChannelController(channelService)
	messageController := chatctl.NewMessageController(messageService)
	fileController := chatctl.NewFileController(fileService)
	reactionController := chatctl.NewReactionController(reactionService)
	pinController := chatctl.NewPinController(pinService)
	searchController := chatctl.NewSearchController(searchService)
	centrifugoController := chatctl.NewCentrifugoController(chatCfg, centrifugoService)

	// --------------------------------------------------
	// Other controllers
	// --------------------------------------------------

	authController := authctl.NewAuthController(cfg)
	profileController := profilectl.NewProfileController(cfg)
	locationController := profilectl.NewLocationController(cfg)
	settingsController := profilectl.NewSettingsController(cfg)
	oauthController := authctl.NewOAuthController(cfg)
	helpSupportController := helpctl.NewHelpSupportController()
	verificationController := kycctl.NewVerificationController(verificationService)
	verificationController.SetIPResolver(ipResolver)

	// --------------------------------------------------
	// Route registration
	// --------------------------------------------------

	authrt.RegisterAuthRoutes(api, authController)
	profilert.RegisterProfileRoutes(api, profileController)
	profilert.RegisterLocationRoutes(api, locationController)
	profilert.RegisterSettingsRoutes(api, settingsController)
	authrt.RegisterOAuthRoutes(api, oauthController)

	partyrt.RegisterPartyRoutes(api)
	kycrt.RegisterVerificationRoutes(api, verificationController)
	authrt.RegisterTwoFactorRoutes(api)

	questboardrt.RegisterQuestApplicationRoutes(api)
	questboardrt.RegisterQuestRoutes(api, questController)
	taskmanagementrt.RegisterTaskManagementRoutes(api)
	guildhallrt.RegisterGuildhallRoutes(api)
	helpandsupportrt.RegisterHelpSupportRoutes(api, helpSupportController)

	questboardrt.RegisterQuestMilestoneRoutes(api, questMilestoneController)
	taskmanagementrt.RegisterMilestoneAttachmentRoutes(api)
	taskmanagementrt.RegisterPartyTaskManagementRoutes(api)
	taskmanagementrt.RegisterFreelancerTaskManagementRoutes(api)
	paymentsrt.RegisterMilestoneFundingRoutes(api, milestoneFundingController)
	paymentsrt.RegisterMilestoneReleaseRoutes(api, milestoneReleaseController)
	walletrt.RegisterWalletRoutes(api, walletController)
	walletrt.RegisterWalletWithdrawalRoutes(api, walletWithdrawalController)
	paymentsrt.RegisterRefundRoutes(api, refundController)

	paymentsrt.RegisterPaymentMethodRoutes(api, paymentMethodController)
	walletrt.RegisterPayoutMethodRoutes(api, payoutMethodController)

	paymentsrt.RegisterWebhookRoutes(api, webhookController)

	// ChatSystem (techguild-chat): 20 /v1/communication/* endpoints
	chatroutes.RegisterCommunicationRoutes(api, postgres.RedisDB, chatCfg.CentrifugoProxySecret,
		channelController, temporaryChannelController, messageController, fileController,
		reactionController, pinController, searchController, centrifugoController,
		chatroutes.RateLimitConfig{
			MessagesPerMin: chatCfg.RateLimitMessagesPerMin,
			FilesPerMin:    chatCfg.RateLimitFilesPerMin,
			SearchPerMin:   chatCfg.RateLimitSearchPerMin,
		})

	// -------- DISABLED (project-based, replaced by Quest flow) --------
	// routes.RegisterContractRoutes(api)
	// routes.RegisterMilestoneRoutes(api)
	// routes.RegisterProjectRoutes(api)
	// routes.RegisterProjectApplicationRoutes(api)
	// routes.RegisterSubmissionRoutes(api)

	port := cfg.Port
	if port == "" {
		port = "8080"
	}

	server := &http.Server{
		Addr:              ":" + port,
		Handler:           router,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	logger.Info("Server started successfully")

	serverErr := make(chan error, 1)

	go func() {
		logger.Info("HTTP server listening on", "address", server.Addr)
		serverErr <- server.ListenAndServe()
	}()

	// wait for either a server error or shutdown signal.
	select {
	case err := <-serverErr:
		if !errors.Is(err, http.ErrServerClosed) {
			logger.Error("HTTP server failed:", "error", err)
		}
		return

	case <-signalCtx.Done():
		logger.Info("Shutdown signal received")
	}

	// give extra http requests time to finish
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	logger.Info("Shutting down the server")

	if err := server.Shutdown(shutdownCtx); err != nil {
		logger.Error("Graceful shutdown failed", "error", err)
		if closeErr := server.Close(); closeErr != nil {
			logger.Error("Server close failed:", "error", closeErr)
		}
	}

	logger.Info("Server gracefully stopped")
}

// {
//   "email": "david@techguild.dev",
//   "password": "Test@1234"
// }
