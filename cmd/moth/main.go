package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	_ "time/tzdata"

	"github.com/Ackberry/moth/internal/access"
	"github.com/Ackberry/moth/internal/ai"
	"github.com/Ackberry/moth/internal/config"
	"github.com/Ackberry/moth/internal/engine"
	"github.com/Ackberry/moth/internal/mail"
	"github.com/Ackberry/moth/internal/routing"
	"github.com/Ackberry/moth/internal/store"
	"github.com/Ackberry/moth/internal/web"
)

func main() {
	log.SetFlags(log.LstdFlags)
	cmd := "serve"
	args := os.Args[1:]
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		cmd, args = args[0], args[1:]
	}
	if cmd == "assist-teco" {
		if err := assistTECO(args); err != nil {
			log.Fatal(err)
		}
		return
	}
	cfg, err := config.Load(".env")
	if err != nil {
		log.Fatal(err)
	}
	switch cmd {
	case "serve":
		if err := serve(cfg); err != nil {
			log.Fatal(err)
		}
	case "owner":
		if err := owner(cfg, args); err != nil {
			log.Fatal(err)
		}
	case "seed":
		if err := seed(cfg); err != nil {
			log.Fatal(err)
		}
	case "demo-mail":
		if err := demoMail(cfg, args); err != nil {
			log.Fatal(err)
		}
	default:
		fmt.Fprintf(os.Stderr, "usage: moth [serve|seed|demo-mail -case ID|owner invite|owner revoke-all|assist-teco FILE]\n")
		os.Exit(2)
	}
}

// owner provisions the single owner's login from the host.
func owner(cfg config.Config, args []string) error {
	if len(args) != 1 {
		return fmt.Errorf("usage: moth owner invite|revoke-all")
	}
	st, err := store.Open(cfg.DataDir)
	if err != nil {
		return err
	}
	auth := access.Owner{Dir: st.Dir()}
	switch args[0] {
	case "invite":
		code, err := auth.Invite(time.Now())
		if err != nil {
			return err
		}
		fmt.Println(code)
		return nil
	case "revoke-all":
		return auth.RevokeAll()
	default:
		return fmt.Errorf("usage: moth owner invite|revoke-all")
	}
}

func serve(cfg config.Config) error {
	eng, err := newEngine(cfg)
	if err != nil {
		return err
	}
	if err := checkProductionData(eng.Store, cfg.Demo); err != nil {
		return err
	}
	s := &web.Server{
		Engine:        eng,
		Demo:          cfg.Demo,
		Mocks:         cfg.Mock,
		Inbox:         cfg.InboxEmail,
		Verify:        cfg.VerifyWebhook,
		WebhookSecret: cfg.WebhookSecret,
		WebhookInbox:  cfg.AgentMailInboxID,
		TickSecret:    cfg.TickSecret,
		PublicURL:     cfg.PublicURL,
	}
	h, err := s.Handler()
	if err != nil {
		return err
	}
	if cfg.TickSecret == "" {
		log.Printf("warning: MOTH_TICK_SECRET is empty, so POST /tick is disabled")
	}
	if cfg.Demo {
		log.Printf("demo controls are on (MOTH_DEMO=true)")
	}
	log.Printf("listening on %s mode=%s mock=%v data=%s", cfg.Addr, web.Mode(cfg.Demo), cfg.Mock, cfg.DataDir)
	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           h,
		ReadHeaderTimeout: 10 * time.Second,
	}
	return srv.ListenAndServe()
}

// checkProductionData stops a production start on a data directory that still holds
// seeded cases, so sample reports are never served next to real ones.
func checkProductionData(st *store.Store, demo bool) error {
	if demo {
		return nil
	}
	list, err := st.List()
	if err != nil {
		return err
	}
	n := 0
	for _, c := range list {
		if c.Demo {
			n++
		}
	}
	if n > 0 {
		return fmt.Errorf("DATA_DIR holds %d case(s) flagged demo; point DATA_DIR at a clean directory or set MOTH_DEMO=true", n)
	}
	return nil
}

// errDemoOnly keeps commands that write sample data off the production path.
var errDemoOnly = errors.New("this command writes sample data and needs MOTH_DEMO=true")

func seed(cfg config.Config) error {
	if !cfg.Demo {
		return errDemoOnly
	}
	eng, err := newEngine(cfg)
	if err != nil {
		return err
	}
	notes, err := eng.Seed(context.Background())
	if err != nil {
		return err
	}
	for _, n := range notes {
		fmt.Println(n)
	}
	return nil
}

func demoMail(cfg config.Config, args []string) error {
	fs := flag.NewFlagSet("demo-mail", flag.ContinueOnError)
	id := fs.String("case", "", "case id")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *id == "" {
		return fmt.Errorf("demo-mail needs -case")
	}
	if !cfg.Demo {
		return errDemoOnly
	}
	eng, err := newEngine(cfg)
	if err != nil {
		return err
	}
	got, err := eng.SimulateClosed(context.Background(), *id)
	if err != nil {
		return err
	}
	if got == "" {
		return fmt.Errorf("the closed email did not match case %s", *id)
	}
	fmt.Println("moved", got, "to awaiting re-photo")
	return nil
}

func newEngine(cfg config.Config) (*engine.Engine, error) {
	st, err := store.Open(cfg.DataDir)
	if err != nil {
		return nil, err
	}
	var decider ai.Decider
	var drafter ai.Drafter
	if cfg.Mock {
		decider = ai.Mock{}
		drafter = ai.Mock{}
	} else {
		if cfg.JevBase != "" {
			decider = &ai.Jev{Base: cfg.JevBase, Key: cfg.JevKey, Model: cfg.JevModel}
		}
		if cfg.OllamaBase != "" {
			drafter = &ai.Ollama{Base: cfg.OllamaBase, Model: cfg.OllamaModel}
		}
	}
	var mailer mail.Mailer
	if cfg.AgentMailBase != "" && cfg.AgentMailInboxID != "" {
		mailer = &mail.Client{Base: cfg.AgentMailBase, InboxID: cfg.AgentMailInboxID, APIKey: cfg.AgentMailKey}
	}
	gis := routing.NewClient(cfg.InventoryRadius, cfg.RoadRadius)
	return &engine.Engine{
		Store:                st,
		Locate:               gis.Locate,
		Decider:              decider,
		Drafter:              drafter,
		Mail:                 mailer,
		Inbox:                cfg.InboxEmail,
		OwnerName:            cfg.OwnerName,
		PublicURL:            cfg.PublicURL,
		StaleAfter:           cfg.StaleAfter,
		NudgeEvery:           cfg.NudgeEvery,
		AllowVerdictOverride: cfg.Mock,
	}, nil
}
