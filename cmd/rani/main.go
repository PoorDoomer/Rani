package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/PoorDoomer/Rani/internal/config"
	"github.com/PoorDoomer/Rani/internal/domain"
	"github.com/PoorDoomer/Rani/internal/store"
	"github.com/PoorDoomer/Rani/internal/web"
)

func openStore(ctx context.Context, cfg *config.Config) (store.Store, error) {
	if cfg.Driver == "memory" {
		return store.NewMemory(), nil
	}
	pst, err := store.NewPostgres(ctx, cfg.DatabaseURL)
	if err != nil {
		return nil, err
	}
	if cfg.AutoMigrate {
		if err := pst.Migrate(ctx); err != nil {
			return nil, err
		}
	}
	return pst, nil
}

func seedBoards(ctx context.Context, st store.Store) {
	boards, err := st.ListBoards(ctx)
	if err != nil || len(boards) > 0 {
		return
	}
	seed := []domain.Board{
		{Slug: "dahk", TitleAr: "ضحك", DescriptionAr: "أحسن الميمز و النكت المغربية"},
		{Slug: "memes", TitleAr: "ميمز", DescriptionAr: "ميمز مغربية و عالمية"},
		{Slug: "kouzina", TitleAr: "كوزينة", DescriptionAr: "الماكلة المغربية و الوصفات"},
		{Slug: "safar", TitleAr: "سفر", DescriptionAr: "بلاصات زوينة في المغرب و برا"},
		{Slug: "fann", TitleAr: "فن", DescriptionAr: "الموسيقى، الرسم، التصوير و الإبداع"},
		{Slug: "ashab", TitleAr: "أصحاب", DescriptionAr: "نقاشات، أسئلة و صداقات"},
		{Slug: "akhra", TitleAr: "أخرى", DescriptionAr: "كلشي اللي ما دخلش فالبوردات"},
		{Slug: "b", TitleAr: "عشوائي", DescriptionAr: "بورد عشوائي — هدر على أي حاجة", ImageRequiredOP: false},
	}
	for i := range seed {
		b := seed[i]
		b.DefaultAnon = "Charmol"
		b.BumpLimit = 300
		b.MaxActiveThreads = 150
		b.ImageRequiredOP = b.Slug != "b"
		if err := st.CreateBoard(ctx, &b); err != nil && !errors.Is(err, store.ErrAlreadyExists) {
			log.Printf("seed board %s: %v", b.Slug, err)
		}
	}
}

func main() {
	healthcheck := flag.Bool("healthcheck", false, "check local /healthz and exit")
	flag.Parse()
	if *healthcheck {
		url := os.Getenv("RANI_HEALTHCHECK_URL")
		if url == "" {
			url = "http://127.0.0.1:8080/healthz"
		}
		cl := &http.Client{Timeout: 3 * time.Second}
		resp, err := cl.Get(url)
		if err != nil || resp.StatusCode != 200 {
			os.Exit(1)
		}
		os.Exit(0)
	}
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("config: %v", err)
	}
	ctx := context.Background()
	st, err := openStore(ctx, cfg)
	if err != nil {
		log.Fatalf("store: %v", err)
	}
	defer st.Close()
	if cfg.Driver == "memory" {
		seedBoards(ctx, st)
	}
	srv, err := web.New(ctx, cfg, st)
	if err != nil {
		log.Fatalf("init: %v", err)
	}
	httpSrv := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       45 * time.Second,
		WriteTimeout:      0, // SSE streams stay open
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}
	go func() {
		log.Printf("Rani (TSWIR.ORG) listening on %s (env=%s driver=%s)", cfg.ListenAddr, cfg.Env, cfg.Driver)
		if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("listen: %v", err)
		}
	}()
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	<-stop
	log.Println("shutting down...")
	shCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = httpSrv.Shutdown(shCtx)
}
