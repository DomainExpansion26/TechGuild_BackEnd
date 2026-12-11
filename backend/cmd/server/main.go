package main

import (
	"context"
	"log"
	"net/http"
	apidoc "techguild-backend/apidoc"
	razorpay "techguild-backend/integrations/razorpay"
	authctl "techguild-backend/modules/auth/controller"
	authrt "techguild-backend/modules/auth/routes"
	guildhallrt "techguild-backend/modules/guildhall/routes"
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

	chatconfig "techguild-chat/config"
	chatctl "techguild-chat/controllers"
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

	cfg, err := config.LoadConfig()
	if err != nil {
		log.Fatal(err)
	}

	postgres.ConnectDatabase()

	migration.Migrate()

	jobs.StartCleanupJob()

	router := gin.Default()

	router.Use(middleware.CORS(cfg))

	router.Static("/uploads", "./uploads")

	router.HEAD("/", func(c *gin.Context) {
		c.Status(http.StatusOK)
	})

	router.GET("/", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"message": "TechGuild API is running"})
	})

	router.GET("/health", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"status": "ok"})
	})

	apiConfig := apidoc.APIConfig()

	api := humagin.New(router, apiConfig)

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
	ipResolver, err := utils.NewIPResolver(cfg.TrustedProxies)
	if err != nil {
		log.Fatalf("IP resolver init: %v", err)
	}
	attemptsRepo := kycrepo.NewAttemptsRepository()
	if err := verificationService.SetRateLimiter(attemptsRepo, ipResolver, cfg.KYCIPPepper); err != nil {
		log.Fatalf("KYC rate limiter init: %v", err)
	}

	kycjobs.StartKYCRouter(context.Background(), verificationService, cfg.RouterIntervalSeconds, 50)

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
	go kycjobs.StartKYCDocumentCleanup(context.Background(), cfg.KYCDocRetentionDays)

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
		log.Fatal(err)
	}

	centrifugoService := chatsvc.NewCentrifugoService(chatCfg, postgres.DB)
	channelService := chatsvc.NewChannelService(postgres.DB, centrifugoService)
	messageService := chatsvc.NewMessageService(postgres.DB, centrifugoService)
	fileService := chatsvc.NewFileService(chatCfg, postgres.DB, centrifugoService)
	reactionService := chatsvc.NewReactionService(postgres.DB, centrifugoService)
	pinService := chatsvc.NewPinService(postgres.DB, centrifugoService)
	searchService := chatsvc.NewSearchService(postgres.DB)

	channelController := chatctl.NewChannelController(channelService)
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

	// ChatSystem (techguild-chat): 18 /v1/communication/* endpoints
	chatroutes.RegisterCommunicationRoutes(api, postgres.RedisDB,
		channelController, messageController, fileController,
		reactionController, pinController, searchController, centrifugoController)

	// -------- DISABLED (project-based, replaced by Quest flow) --------
	// routes.RegisterContractRoutes(api)
	// routes.RegisterMilestoneRoutes(api)
	// routes.RegisterProjectRoutes(api)
	// routes.RegisterProjectApplicationRoutes(api)
	// routes.RegisterSubmissionRoutes(api)

	log.Println("Server running on :8080")

	if err := router.Run(":8080"); err != nil {
		log.Fatal(err)
	}
}

// {
//   "email": "david@techguild.dev",
//   "password": "Test@1234"
// }
