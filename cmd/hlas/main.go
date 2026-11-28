// Command hlas runs the hlas. server and its maintenance commands.
//
//	hlas                         start the server (same as "hlas serve")
//	hlas backup FILE             write a consistent copy of the live database
//	hlas moderator add NAME ROLE create a moderator (ROLE: moderator|admin)
//	hlas moderator disable NAME  disable a moderator and end their sessions
//	hlas seed-test               insert clearly marked test data (development only)
//	hlas purge-test              delete all test data
//	hlas ai-symmetry FILE        run the political symmetry suite against the configured AI
//
// Configuration is read from environment variables; see .env.example.
package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/hlas-cz/hlas/internal/auth"
	"github.com/hlas-cz/hlas/internal/locale"
	"github.com/hlas-cz/hlas/internal/mod"
	"github.com/hlas-cz/hlas/internal/store"
	"github.com/hlas-cz/hlas/internal/web"
)

var version = "dev"

func main() {
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	args := os.Args[1:]
	cmd := "serve"
	if len(args) > 0 {
		cmd, args = args[0], args[1:]
	}
	var err error
	switch cmd {
	case "serve":
		err = serve(log)
	case "backup":
		err = backup(args)
	case "moderator":
		err = moderator(args)
	case "seed-test":
		err = seedTest()
	case "purge-test":
		err = purgeTest()
	case "ai-symmetry":
		err = aiSymmetry(args)
	case "version":
		fmt.Println(version)
	default:
		err = fmt.Errorf("neznámý příkaz %q", cmd)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "chyba:", err)
		os.Exit(1)
	}
}

func env(k, def string) string {
	if v := strings.TrimSpace(os.Getenv(k)); v != "" {
		return v
	}
	return def
}

func production() bool { return env("HLAS_ENV", "development") == "production" }

func openStore() (*store.Store, error) {
	path := env("HLAS_DB", "data/hlas.db")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	return store.Open(path)
}

// secret returns HLAS_SECRET. In development a random secret is generated
// once and kept next to the database so local runs need no configuration.
// Changing the secret invalidates all browser identities (everyone could
// vote again) — keep it stable and private.
func secret() ([]byte, error) {
	if v := os.Getenv("HLAS_SECRET"); v != "" {
		b, err := hex.DecodeString(v)
		if err != nil || len(b) < 32 {
			return nil, errors.New("HLAS_SECRET musí být alespoň 64 hexadecimálních znaků (openssl rand -hex 32)")
		}
		return b, nil
	}
	if production() {
		return nil, errors.New("v produkci musí být nastaven HLAS_SECRET")
	}
	path := filepath.Join(filepath.Dir(env("HLAS_DB", "data/hlas.db")), "dev-secret.key")
	if b, err := os.ReadFile(path); err == nil {
		return hex.DecodeString(strings.TrimSpace(string(b)))
	}
	b := make([]byte, 32)
	rand.Read(b)
	if err := os.WriteFile(path, []byte(hex.EncodeToString(b)), 0o600); err != nil {
		return nil, err
	}
	return b, nil
}

func serve(log *slog.Logger) error {
	sec, err := secret()
	if err != nil {
		return err
	}
	st, err := openStore()
	if err != nil {
		return err
	}
	defer st.Close()
	cfg := web.Config{
		Production:      production(),
		BaseURL:         env("HLAS_BASE_URL", ""),
		TrustProxy:      env("HLAS_TRUST_PROXY", ""),
		SourceURL:       env("HLAS_SOURCE_URL", ""),
		OperatorName:    env("OPERATOR_NAME", ""),
		OperatorAddress: env("OPERATOR_ADDRESS", ""),
		OperatorID:      env("OPERATOR_ID", ""),
		OperatorEmail:   env("OPERATOR_EMAIL", ""),
		Funding:         env("FUNDING_INFO", ""),
		Countries:       locale.NewSet(env("HLAS_COUNTRIES", "CZ")),
		GeoHeader:       env("HLAS_GEO_HEADER", ""),
	}
	if cfg.GeoHeader == "" && cfg.TrustProxy == "cloudflare" {
		cfg.GeoHeader = "CF-IPCountry" // Cloudflare's IP geolocation; we never see a location database
	}
	if cfg.Production {
		if !strings.HasPrefix(cfg.BaseURL, "https://") {
			return errors.New("v produkci musí HLAS_BASE_URL začínat https://")
		}
		if n, err := st.TestDataCount(); err != nil || n > 0 {
			return fmt.Errorf("databáze obsahuje %d testovacích záznamů; v produkci je nejprve odstraňte příkazem 'hlas purge-test'", n)
		}
		if cfg.OperatorName == "" || cfg.OperatorEmail == "" {
			log.Warn("OPERATOR_NAME / OPERATOR_EMAIL nejsou nastaveny – zákonná identifikace provozovatele chybí")
		}
	}
	switch cfg.TrustProxy {
	case "", "xff", "cloudflare":
	default:
		return errors.New("HLAS_TRUST_PROXY musí být prázdné, xff nebo cloudflare")
	}
	mailer := &mod.Mailer{
		To: env("MODERATION_EMAIL", ""), Host: env("SMTP_HOST", ""), Port: env("SMTP_PORT", "587"),
		User: env("SMTP_USER", ""), Password: os.Getenv("SMTP_PASSWORD"), From: env("SMTP_FROM", ""), BaseURL: cfg.BaseURL,
	}
	var classifier mod.Classifier
	if ep := env("AI_ENDPOINT", ""); ep != "" {
		classifier = &mod.HTTPClassifier{Endpoint: ep, ModelID: env("AI_MODEL", ""), APIKey: os.Getenv("AI_API_KEY")}
		log.Info("AI předklasifikace zapnuta", "model", env("AI_MODEL", ""))
	}
	srv, err := web.New(cfg, st, sec, mailer, classifier, log)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	srv.Run(ctx)
	hs := &http.Server{
		Addr:              env("HLAS_ADDR", ":8080"),
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    16 << 10,
	}
	go func() {
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		hs.Shutdown(sctx)
	}()
	cert, key := env("HLAS_TLS_CERT", ""), env("HLAS_TLS_KEY", "")
	log.Info("hlas. běží", "addr", hs.Addr, "production", cfg.Production, "tls", cert != "", "version", version)
	if cert != "" {
		// Direct TLS with post-quantum hybrid key exchange (see web.TLSConfig).
		hs.TLSConfig = web.TLSConfig()
		err = hs.ListenAndServeTLS(cert, key)
	} else {
		err = hs.ListenAndServe()
	}
	if err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func backup(args []string) error {
	if len(args) != 1 {
		return errors.New("použití: hlas backup SOUBOR")
	}
	if _, err := os.Stat(args[0]); err == nil {
		return fmt.Errorf("soubor %s již existuje", args[0])
	}
	st, err := openStore()
	if err != nil {
		return err
	}
	defer st.Close()
	if err := st.Backup(context.Background(), args[0]); err != nil {
		return err
	}
	fmt.Println("záloha uložena:", args[0])
	return nil
}

func moderator(args []string) error {
	if len(args) < 2 {
		return errors.New("použití: hlas moderator add JMÉNO moderator|admin  |  hlas moderator disable JMÉNO")
	}
	st, err := openStore()
	if err != nil {
		return err
	}
	defer st.Close()
	switch args[0] {
	case "add":
		if len(args) != 3 {
			return errors.New("použití: hlas moderator add JMÉNO moderator|admin")
		}
		// A generated password avoids weak choices and shell history leaks.
		pw := auth.RandomToken(18)
		hash, err := auth.HashPassword(pw)
		if err != nil {
			return err
		}
		totp := auth.NewTOTPSecret()
		if _, err := st.CreateModerator(args[1], hash, totp, args[2]); err != nil {
			return err
		}
		fmt.Printf("Moderátor %q vytvořen (role %s).\n\nHeslo (zobrazí se jen nyní):\n  %s\n\nTOTP tajemství pro autentizační aplikaci:\n  %s\n  %s\n",
			args[1], args[2], pw, totp, auth.TOTPURI(totp, args[1]))
		return nil
	case "disable":
		return st.SetModeratorDisabled(args[1], true)
	}
	return errors.New("neznámý podpříkaz")
}

func seedTest() error {
	if production() {
		return errors.New("testovací data nelze vložit v produkci")
	}
	st, err := openStore()
	if err != nil {
		return err
	}
	defer st.Close()
	// Neutral example texts, stored with is_test=1 and shown with a TEST
	// badge. They demonstrate the UI (hashtags, links, escaping, wrapping);
	// none of them is a statement by a real person.
	samples := []struct{ nick, body, url string }{
		{"", "Kdyby každé město zveřejnilo rozpočet v jedné přehledné tabulce, ušetřilo by to spoustu dohadů. #transparentnost", ""},
		{"Jana", "Ranní vlak z Brna zase plný. Jezdí někdo pravidelně a má tip, kterým spojem jet? #doprava", ""},
		{"", "Jaký máte názor na čtyřdenní pracovní týden? Zajímají mě zkušenosti, ne ideologie. #ekonomika", ""},
		{"Petr", "Programy #ANO, #ODS i #SPD k bydlení doporučuji číst v originále, ne ve shrnutích.", ""},
		{"", "Dnešní zápas byl napínavý do poslední minuty. #sport", ""},
		{"tester", "Zdrojový kód je veřejný, algoritmus si může zkontrolovat kdokoli.", "https://github.com/hlas-cz/hlas"},
		{"", "Má smysl zavést povinné volby? Argumenty pro i proti prosím. #politika", ""},
		{"Eva", "Víkendový tip: knihovny často nabízejí e-knihy zdarma. #kultura", ""},
		{"", "Tohle se nevykoná: <script>alert(1)</script> <b>tučně?</b> #bezpecnost", ""},
		{"", "Kdo sleduje #ODS a #ANO debatu o rozpočtu? Zajímají mě čísla, ne hesla.", ""},
		{"Tomáš", "Trendy nahoře se řadí jen podle počtu příspěvků. #SPD #Piráti #STAN", ""},
		{"", "Dlouhý text pro kontrolu zalamování: " + strings.Repeat("slovo ", 40) + "#test", ""},
	}
	for i, s := range samples {
		nonce := []byte(fmt.Sprint("test-nonce-", i))
		trip := ""
		if s.nick != "" {
			trip = "test"
		}
		if _, err := st.CreatePost(store.NewPost{Country: "CZ", Nickname: s.nick, Tripcode: trip,
			Body: s.body, URL: s.url, AuthorKey: []byte("test"), Nonce: nonce, IsTest: true}); err != nil && !errors.Is(err, store.ErrDuplicate) {
			return err
		}
	}
	fmt.Println("Vloženo", len(samples), "testovacích příspěvků (is_test=1, štítek TEST). Odstranění: hlas purge-test")
	return nil
}

func purgeTest() error {
	st, err := openStore()
	if err != nil {
		return err
	}
	defer st.Close()
	n, err := st.PurgeTestData()
	if err != nil {
		return err
	}
	fmt.Println("odstraněno testovacích příspěvků:", n)
	return nil
}

func aiSymmetry(args []string) error {
	if len(args) != 1 {
		return errors.New("použití: hlas ai-symmetry internal/mod/testdata/symmetry.json")
	}
	ep := env("AI_ENDPOINT", "")
	if ep == "" {
		return errors.New("AI_ENDPOINT není nastaven")
	}
	b, err := os.ReadFile(args[0])
	if err != nil {
		return err
	}
	suite, err := mod.LoadSymmetrySuite(b)
	if err != nil {
		return err
	}
	c := &mod.HTTPClassifier{Endpoint: ep, ModelID: env("AI_MODEL", ""), APIKey: os.Getenv("AI_API_KEY")}
	v, err := mod.RunSymmetry(context.Background(), c, suite)
	if err != nil {
		return err
	}
	for _, x := range v {
		fmt.Printf("✗ %s\n  %s\n", x.Template, x.Detail)
	}
	fmt.Printf("%d šablon × %d aktérů, %d problémů\n", len(suite.Cases), len(suite.Actors), len(v))
	if len(v) > 0 {
		return errors.New("test symetrie neprošel")
	}
	return nil
}
