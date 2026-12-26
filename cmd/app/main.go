package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"closerai/internal/auth"
	authapi "closerai/internal/auth/api"
	authapp "closerai/internal/auth/app"
	"closerai/internal/bot"
	botdomain "closerai/internal/bot/domain"
	"closerai/internal/conversation"
	convapp "closerai/internal/conversation/app"
	"closerai/internal/kernel"
	"closerai/internal/knowledge"
	knowledgedomain "closerai/internal/knowledge/domain"
	"closerai/internal/platform/config"
	"closerai/internal/platform/crypto"
	"closerai/internal/platform/db"
	"closerai/internal/platform/eventbus"
	"closerai/internal/platform/httpx"
	"closerai/internal/platform/jobs"
	"closerai/internal/platform/limits"
	"closerai/internal/platform/llm"
	"closerai/internal/platform/llm/chatapi"
	"closerai/internal/platform/llm/ollama"
	"closerai/internal/platform/logger"
	"closerai/internal/platform/lookup"
	"closerai/internal/platform/mailer"
	"closerai/internal/rag"
	ragapi "closerai/internal/rag/api"
	"closerai/internal/support"
	"closerai/internal/telegram"
	"closerai/internal/tenant"
	"closerai/internal/verdict"
	verdictapi "closerai/internal/verdict/api"
	"closerai/web"
)

func main() {
	if err := run(); err != nil {
		slog.Error("app stopped", "err", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	log := logger.New(cfg.IsDev())
	slog.SetDefault(log)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	pool, err := db.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()

	if err := db.Migrate(ctx, pool); err != nil {
		return err
	}
	if err := jobs.Migrate(ctx, pool); err != nil {
		return err
	}

	p, err := newPlatform(ctx, cfg, log, pool)
	if err != nil {
		return err
	}

	// Модули регистрируют воркеры в p.Jobs внутри newRouter, поэтому очередь
	// запускается после него, но до приёма HTTP-запросов.
	router, mods, err := newRouter(cfg, p)
	if err != nil {
		return err
	}
	if err := p.Jobs.Start(ctx); err != nil {
		return err
	}
	// Приём апдейтов — после очереди: на каждое сообщение ставится задача ответа.
	if cfg.IsDev() && strings.TrimSpace(cfg.TelegramBotToken) != "" {
		botCtx, cancel := context.WithTimeout(ctx, 50*time.Second)
		if err := configureTestBot(botCtx, cfg, pool, mods); err != nil {
			log.Warn("тестовый бот не настроен полностью", "err", err)
		}
		cancel()
	}
	if cfg.TelegramMode == "webhook" {
		if err := mods.Bot.Service.RestoreWebhooks(ctx); err != nil {
			log.Warn("часть вебхуков не удалось восстановить", "err", err)
		}
	}
	if err := mods.Telegram.Start(ctx); err != nil {
		return err
	}

	srv := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           router,
		ReadHeaderTimeout: 10 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		log.Info("http server started", "addr", cfg.HTTPAddr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	select {
	case <-ctx.Done():
	case err := <-errCh:
		return err
	}

	log.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	// Сначала приём (HTTP и polling) — новые задачи больше не ставятся,
	// потом очередь задач.
	httpErr := srv.Shutdown(shutdownCtx)
	mods.Telegram.Stop()
	jobsErr := p.Jobs.Stop(shutdownCtx)
	return errors.Join(httpErr, jobsErr)
}

// platform — общая инфраструктура, которую main раздаёт контекстам.
type platform struct {
	Pool   *pgxpool.Pool
	Tx     *db.TxManager
	Events *eventbus.Bus // доменные события (kernel.Event)
	Jobs   *jobs.Queue   // фоновые задачи (river)
	LLM    llm.Provider
	Mail   mailer.Sender
	Limits *limits.Store
	Cipher *crypto.Cipher // шифрование секретов (токены ботов)
}

func newPlatform(ctx context.Context, cfg config.Config, log *slog.Logger, pool *pgxpool.Pool) (*platform, error) {
	mail, err := newMailer(cfg)
	if err != nil {
		return nil, err
	}
	cipher, err := crypto.New(cfg.EncryptionKey)
	if err != nil {
		return nil, fmt.Errorf("ENCRYPTION_KEY: %w", err)
	}
	ai, err := ollama.New(ollama.Config{
		URL: cfg.OllamaURL, ChatModel: cfg.LLMChatModel, EmbedModel: cfg.LLMEmbedModel,
	})
	if err != nil {
		return nil, err
	}
	// Недоступная Ollama не мешает старту: панель и Telegram работают и без
	// модели, а вызовы LLM вернут llm.ErrUnavailable.
	pingCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if err := ai.Ping(pingCtx); err != nil {
		log.Warn("Ollama недоступна, ответы бота и индексация работать не будут", "url", cfg.OllamaURL, "err", err)
	}
	var provider llm.Provider = ai
	if cfg.LLMChatAPIURL != "" || cfg.LLMChatAPIKey != "" {
		provider, err = chatapi.New(cfg.LLMChatAPIURL, cfg.LLMChatAPIKey, cfg.LLMChatModel, ai)
		if err != nil {
			return nil, err
		}
		log.Info("external chat API configured", "model", cfg.LLMChatModel)
	}
	limiter := &limits.Store{Pool: pool, DailyBudget: cfg.GenerationDailyBudget, GlobalConcurrent: cfg.GenerationGlobalConcurrent, TenantConcurrent: cfg.GenerationTenantConcurrent}
	if err := limiter.Cleanup(ctx); err != nil {
		return nil, err
	}
	go func() {
		ticker := time.NewTicker(time.Hour)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if err := limiter.Cleanup(ctx); err != nil {
					log.Error("limits cleanup failed", "err", err)
				}
			}
		}
	}()
	provider = limits.Provider{Provider: provider, Store: limiter}
	return &platform{Limits: limiter,
		Pool:   pool,
		Tx:     db.NewTxManager(pool),
		Events: eventbus.New(log),
		Jobs:   jobs.New(pool, log, jobs.Config{MaxWorkers: cfg.JobsMaxWorkers}),
		LLM:    provider,
		Mail:   mail,
		Cipher: cipher,
	}, nil
}

// modules — контексты, которым main управляет после сборки (запуск/остановка).
type modules struct {
	Support      *support.Service
	Conversation *conversation.Module
	Bot          *bot.Module
	Telegram     *telegram.Module
}

func newRouter(cfg config.Config, p *platform) (*gin.Engine, *modules, error) {
	tools, err := lookup.Load(cfg.AgentToolsFile)
	if err != nil {
		return nil, nil, fmt.Errorf("agent tools: %w", err)
	}
	pool := p.Pool
	if !cfg.IsDev() {
		gin.SetMode(gin.ReleaseMode)
	}
	r := gin.New()
	if err := r.SetTrustedProxies(cfg.TrustedProxies); err != nil {
		return nil, nil, err
	}
	r.Use(gin.Logger(), gin.Recovery())

	r.GET("/version", func(c *gin.Context) {
		var schema int64
		if err := pool.QueryRow(c.Request.Context(), "SELECT max(version_id) FROM goose_db_version WHERE is_applied").Scan(&schema); err != nil {
			c.Status(503)
			return
		}
		c.Header("Cache-Control", "no-store")
		c.JSON(200, gin.H{"version": support.Revision(), "schema": schema})
	})
	r.GET("/healthz", func(c *gin.Context) {
		if err := pool.Ping(c.Request.Context()); err != nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"status": "db unavailable"})
			return
		}
		c.JSON(http.StatusOK, gin.H{"status": "ok"})
	})

	// Сборка ограниченных контекстов. Контексты общаются только через
	// публичные сервисы (app) и порты; адаптеры между ними собираются здесь.
	tenantMod := tenant.New(pool)
	authMod, err := auth.New(auth.Deps{
		Pool: pool,
		Tx:   p.Tx,
		// auth создаёт компанию в своей транзакции регистрации (TxManager)
		Tenants: authapp.TenantCreatorFunc(func(ctx context.Context, name string) (uuid.UUID, error) {
			t, err := tenantMod.Service.Create(ctx, name)
			return t.ID, err
		}),
		Mailer:       p.Mail,
		JWTSecret:    cfg.JWTSecret,
		SecureCookie: strings.HasPrefix(cfg.PublicURL, "https://"),
		PublicURL:    cfg.PublicURL,
	})
	if err != nil {
		return nil, nil, err
	}

	botMod, err := bot.New(bot.Deps{
		Pool:      pool,
		Tx:        p.Tx,
		Events:    p.Events,
		Cipher:    p.Cipher,
		Log:       slog.Default(),
		Mode:      cfg.TelegramMode,
		PublicURL: cfg.PublicURL,

		TelegramURL: cfg.TelegramAPIURL,
	})
	if err != nil {
		return nil, nil, err
	}

	// telegram и conversation зависят друг от друга (входящие ↔ отправка),
	// поэтому telegram получает ссылку на сервис диалогов, который
	// появится строкой ниже.
	vendor := "ollama"
	if cfg.LLMChatAPIURL != "" {
		vendor = "chatapi"
	}
	model := llm.Journal{Provider: p.LLM, Pool: pool, Vendor: vendor, Model: cfg.LLMChatModel}
	var secondary string
	if cfg.BackupURL != "" || cfg.BackupModel != "" || cfg.BackupKey != "" {
		if cfg.LLMChatAPIURL == "" {
			return nil, nil, errors.New("reserve requires a primary chat API")
		}
		backup, err := chatapi.New(cfg.BackupURL, cfg.BackupKey, cfg.BackupModel, p.LLM)
		if err != nil {
			return nil, nil, fmt.Errorf("reserve: %w", err)
		}
		u, _ := url.Parse(strings.TrimSpace(cfg.BackupURL))
		secondary = fmt.Sprintf("%s · %s · %.12x", u.Host, strings.TrimSpace(cfg.BackupModel), sha256.Sum256([]byte(u.String())))
		model.Backup = &llm.Journal{Provider: limits.Provider{Provider: backup, Store: p.Limits}, Pool: pool, Vendor: "chatapi", Model: cfg.BackupModel}
		model.Approved = func(ctx context.Context, t, b uuid.UUID) bool {
			var ok bool
			err := pool.QueryRow(ctx, `SELECT EXISTS(SELECT FROM support_routes r JOIN bots b ON b.id=r.bot_id WHERE b.tenant_id=$1 AND b.id=$2 AND r.profile=$3)`, t, b, secondary).Scan(&ok)
			return err == nil && ok
		}
	}
	knowledgeMod := knowledge.New(pool, p.Jobs, p.LLM, cfg.LLMEmbedModel, knowledgedomain.ChunkOptions{
		MaxRunes: cfg.RAGChunkRunes, OverlapRunes: cfg.RAGChunkOverlapRunes,
	})
	ragService := rag.New(knowledgeMod, model, cfg.RAGContextTokens)
	features := &telegramFeatures{journal: model, speech: support.Transcriber{Endpoint: cfg.SpeechURL, Key: cfg.SpeechKey, Model: cfg.SpeechModel}, knowledge: knowledgeMod, rag: ragService, bots: botMod.Service}
	var convSvc *convapp.Service
	tgMod, err := telegram.New(telegram.Deps{
		Admission: telegramAdmission(p.Limits),
		Bots:      botDirectory{bots: botMod.Service},
		Inbox:     inbox{conv: &convSvc, features: features},
		Inline:    features,
		Jobs:      p.Jobs,
		Events:    p.Events,
		Log:       slog.Default(),
		Mode:      cfg.TelegramMode,
		APIURL:    cfg.TelegramAPIURL,
	})
	if err != nil {
		return nil, nil, err
	}
	features.telegram = tgMod.Service
	supportMod := support.New(pool, p.Jobs, sender{tg: tgMod.Service}, model)
	supportMod.Tools = tools
	supportMod.Ops = support.Operations{ProbeBackup: model.Backup, Embed: cfg.LLMEmbedModel, Backup: secondary, Budget: cfg.GenerationDailyBudget, SMTPHost: cfg.SMTPHost, SMTPPort: cfg.SMTPPort, Telegram: botMod.Service.CheckConnection, Secure: strings.HasPrefix(cfg.PublicURL, "https://")}
	if cfg.OllamaURL != "" {
		probes := map[string]support.Probe{"ollama": support.HTTPProbe(cfg.OllamaURL, "", "")}
		if cfg.SpeechURL != "" {
			probes["speech"] = support.HTTPProbe(cfg.SpeechURL, "", "")
		}
		if cfg.LLMChatAPIURL != "" {
			probes["primary_api"] = support.HTTPProbe(cfg.LLMChatAPIURL, cfg.LLMChatAPIKey, cfg.LLMChatModel)
		}
		if cfg.BackupURL != "" {
			probes["backup_api"] = support.HTTPProbe(cfg.BackupURL, cfg.BackupKey, cfg.BackupModel)
		}
		supportMod.Ops.Probes = probes
	}
	supportMod.WidgetRoutes(r, p.Limits)
	supportMod.Vendor, supportMod.Model = vendor, cfg.LLMChatModel
	supportMod.Profile = fmt.Sprint(vendor, "/", cfg.LLMChatModel, "/", cfg.LLMEmbedModel, "/", rag.PromptVersion, "/", cfg.RAGContextTokens)
	features.support = supportMod
	supportMod.UploadPolicy = func(ctx context.Context, t uuid.UUID, title, name string, data []byte) (uuid.UUID, error) {
		doc, err := knowledgeMod.Upload(ctx, t, title, name, data)
		return doc.ID, err
	}
	supportMod.PolicyAnswer = func(ctx context.Context, bot, tenant, doc uuid.UUID, question string) (support.PolicyAnswer, error) {
		b, err := botMod.Service.Get(ctx, tenant, bot)
		if err != nil {
			return support.PolicyAnswer{}, err
		}
		style := support.OperatorContext(ctx)
		var history []rag.Turn
		for _, h := range style.History {
			history = append(history, rag.Turn{Role: h.Role, Text: h.Text})
		}
		r, err := ragService.Answer(ctx, rag.Request{TenantID: tenant, Scope: kernel.KnowledgeScope{Audience: bot, PreviewDocument: doc}, History: history, SystemPrompt: style.Instruction + b.Settings.SystemPrompt, Threshold: float64(b.Settings.HandoffThreshold), Question: question})
		if err != nil {
			return support.PolicyAnswer{}, err
		}
		if r.FailureStage != "" {
			return support.PolicyAnswer{}, errors.New("модель временно недоступна")
		}
		a := support.PolicyAnswer{Text: r.Text, Handoff: r.Handoff, Usage: r.Usage, Reason: r.Detail, Sources: r.Cited}
		if a.Reason == "" {
			a.Reason = r.Reason
		}
		for _, src := range r.Sources {
			a.Documents = append(a.Documents, src.DocumentID)
		}
		if r.Usage != nil {
			a.Tokens = r.Usage.Total
		}
		return a, nil
	}
	supportMod.PublishFAQ = func(ctx context.Context, tenant uuid.UUID, title, text string) (uuid.UUID, error) {
		doc, err := knowledgeMod.Upload(ctx, tenant, title, "approved-faq.md", []byte(text))
		return doc.ID, err
	}
	convMod, err := conversation.New(conversation.Deps{
		Pool:    pool,
		Tx:      p.Tx,
		Events:  p.Events,
		Jobs:    p.Jobs,
		Answers: ragAnswers{service: ragService, bots: botMod.Service},
		Support: supportMod, CloseAfter: cfg.ConversationAutoClose,
		DemoFAQ: cfg.TelegramDemoFAQ,
		Bots:    botProfile{bots: botMod.Service},
		Sender:  sender{tg: tgMod.Service},
	})
	if err != nil {
		return nil, nil, err
	}
	convSvc = convMod.Service
	verdictSvc := &verdict.Service{Pool: pool, History: convSvc, Model: model}
	verdict.Register(verdictSvc, p.Jobs, p.Events)
	supportMod.Note = convSvc.InternalNote

	tgMod.Routes(r) // /tg/webhook/:botID — публичный, проверка по секрету

	api := r.Group("/api")
	authMod.Routes(api) // /auth/* публичные, остальное auth-модуль защищает сам

	// Всё, что ниже, доступно только авторизованным; tenant_id берётся из токена.
	private := api.Group("", authMod.Middleware())
	tenantMod.Routes(private)
	botMod.Routes(private)
	knowledgeMod.Routes(private)
	convMod.Routes(private)
	verdictapi.Routes(private, verdictSvc)
	private.Use(func(c *gin.Context) {
		endpoint := c.FullPath()
		if endpoint == "/api/rag/test" || endpoint == "/api/support/:bot/cases/:chat/assist" || endpoint == "/api/support/:bot/check-live" || endpoint == "/api/support/:bot/tools/:code/check" || endpoint == "/api/support/:bot/cases/:chat/data/:code" {
			id := authapi.FromContext(c)
			for _, rule := range []struct {
				key string
				n   int
			}{{"rag:tenant:" + id.TenantID.String(), 60}, {"rag:user:" + id.UserID.String(), 10}} {
				wait, err := p.Limits.Allow(c.Request.Context(), rule.key, rule.n, time.Minute)
				if err != nil {
					c.AbortWithStatus(503)
					return
				}
				if wait > 0 {
					httpx.Fail(c, &limits.Exceeded{RetryAfter: wait})
					return
				}
			}
		}
		c.Next()
	})
	supportMod.Routes(private, authapi.FromContext, authapi.RequireRole(kernel.RoleOwner))
	ragapi.Routes(private, ragService, func(c *gin.Context, id uuid.UUID) (string, float64, error) {
		if id == uuid.Nil {
			return "", botdomain.DefaultHandoffThreshold, nil
		}
		b, err := botMod.Service.Get(c.Request.Context(), authapi.FromContext(c).TenantID, id)
		if errors.Is(err, botdomain.ErrNotFound) {
			return "", 0, httpx.ErrNotFound
		}
		return b.Settings.SystemPrompt, float64(b.Settings.HandoffThreshold), err
	})

	r.NoRoute(httpx.Frontend(web.Dist()))
	return r, &modules{Telegram: tgMod, Bot: botMod, Support: supportMod, Conversation: convMod}, nil
}

func newMailer(cfg config.Config) (mailer.Sender, error) {
	if cfg.SMTPHost == "" {
		if !cfg.IsDev() {
			slog.Warn("SMTP_HOST не задан: письма с кодами не отправляются, а пишутся в лог")
		}
		return mailer.LogSender{}, nil
	}
	return mailer.NewSMTP(mailer.SMTPConfig{
		Host: cfg.SMTPHost, Port: cfg.SMTPPort, User: cfg.SMTPUser,
		Password: cfg.SMTPPassword, From: cfg.SMTPFrom,
	})
}
