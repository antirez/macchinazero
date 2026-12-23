// Macchina Zero is a server-rendered news and discussion site backed by Redis.
package main

import (
	"context"
	"embed"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/go-webauthn/webauthn/webauthn"
)

//go:embed web/* scripts/*.lua locales/*.json
var files embed.FS

type app struct {
	passkeys   *webauthn.WebAuthn
	operator   string
	Controller string
	Confirmed  bool
	mirror     bool
	*store
	origin      string
	host        string
	secure      bool
	proxy       bool
	en, it      *siteResources
	slots       chan struct{}
	mineStreams chan struct{}
	watchCtx    context.Context
	mineLobby   mineLobby
	room        *chatRoom
	threads     requestGate
	cards       requestGate
	drafts      requestGate
	linkPool    previewPool
	linkHTTP    http.RoundTripper
	limit       admission
	cache       pageCache
	started     time.Time
	model       *moderator
	bot         *telegram
	Required    int
	Reports     int
}

const (
	defaultReports = 3
	requestLimit   = 96
)

func newApp(db *store, origin string) (*app, error) {
	u, err := url.Parse(origin)
	if err != nil || u.Hostname() == "" || u.User != nil || u.Path != "" ||
		u.RawQuery != "" || u.Fragment != "" || u.Scheme+"://"+u.Host != origin {
		return nil, fmt.Errorf("origin must be a scheme and host, without a trailing slash")
	}
	ip := net.ParseIP(u.Hostname())
	if u.Scheme != "https" && !(u.Scheme == "http" && (ip.IsLoopback() || u.Hostname() == "localhost")) {
		return nil, fmt.Errorf("HTTP is allowed only on loopback")
	}
	var passkeys *webauthn.WebAuthn
	if ip == nil {
		if passkeys, err = newPasskeyService(u.Hostname(), origin); err != nil {
			return nil, err
		}
	}
	en, err := englishSite()
	if err != nil {
		return nil, err
	}
	it, err := italianSite()
	if err != nil {
		return nil, err
	}
	return &app{store: db, passkeys: passkeys, started: time.Now(), origin: origin, host: u.Host, secure: u.Scheme == "https",
		en: en, it: it, Required: defaultBackers, Reports: defaultReports,
		slots:       make(chan struct{}, requestLimit),
		mineStreams: make(chan struct{}, 48),
		watchCtx:    context.Background(),
		threads:     newRequestGate(12, 24),
		cards:       newRequestGate(4, 8),
		linkPool:    newPreviewPool(4, 12),
		linkHTTP:    linkTransport,
		drafts:      newRequestGate(4, 8)}, nil
}

// systemd owns the socket and controls which local processes can reach it.
// Accept exactly one Unix listener, never a TCP socket passed by mistake.
func listen(addr string) (net.Listener, error) {
	if addr != "systemd" {
		return net.Listen("tcp", addr)
	}
	if os.Getenv("LISTEN_PID") != fmt.Sprint(os.Getpid()) || os.Getenv("LISTEN_FDS") != "1" {
		return nil, fmt.Errorf("expected a single socket from systemd")
	}
	f := os.NewFile(3, "http.socket")
	defer f.Close()
	l, err := net.FileListener(f)
	if err != nil {
		return nil, err
	}
	if _, ok := l.(*net.UnixListener); !ok {
		l.Close()
		return nil, fmt.Errorf("expected a Unix socket from systemd")
	}
	return l, nil
}

func main() {
	addr := flag.String("listen", "127.0.0.1:8080", "HTTP listen address or systemd")
	origin := flag.String("origin", "http://127.0.0.1:8080", "public origin")
	proxy := flag.Bool("proxy", false, "trust a loopback or Unix socket proxy that overwrites X-Real-IP")
	zone := flag.String("timezone", "", "initial IANA time zone (defaults to UTC)")
	lang := flag.String("lang", "", "initial site language (en or it, defaults to en)")
	founder := flag.String("founder", "", "create a founder and moderator, print their key, then exit")
	demo := flag.Bool("demo", false, "serve example content in a separate Redis namespace on loopback")
	required := flag.Int("backers", defaultBackers, "additional paid votes needed to open a proposed community")
	reports := flag.Int("reports", defaultReports, "distinct reports needed to queue a story or comment for moderators")
	index := flag.Bool("index-members", false, "index legacy account keys supplied on stdin and exit")
	replay := flag.Bool("replay-retirements", false, "offline restore only, apply a verified retirement journal on stdin and exit")
	flag.Parse()
	if *lang != "" && !locale(*lang).valid() {
		log.Fatal("use -lang en or -lang it")
	}
	if *zone != "" {
		if _, err := loadZone(*zone); err != nil {
			log.Fatalf("use an IANA time zone such as Europe/Rome or UTC, got %q", *zone)
		}
	}
	if *reports < 1 || *reports > 1000 {
		log.Fatal("reports must be between 1 and 1000")
	}
	if *addr == "systemd" && !*proxy {
		log.Fatal("systemd sockets require -proxy")
	}
	if *required < 1 || *required >= founderLimit {
		log.Fatalf("backers must be between 1 and %d", founderLimit-1)
	}

	prefix := "mz:"
	if *demo {
		host, _, err := net.SplitHostPort(*addr)
		if err != nil || !net.ParseIP(host).IsLoopback() || *proxy {
			log.Fatal("demo requires a loopback listener without a proxy")
		}
		prefix = "mzdemo:"
	}
	endpoint := os.Getenv("REDIS_URL")
	if endpoint == "" {
		endpoint = "redis://127.0.0.1:6379"
	}
	db, err := openStore(prefix, endpoint, os.Getenv("MZ_RANGES"))
	if err != nil {
		log.Fatal(err)
	}
	defer db.close()
	if *index || *replay {
		if *index {
			err = db.indexMembers(os.Stdin)
		} else {
			if !strings.HasPrefix(endpoint, "/") || *addr == "systemd" {
				log.Fatal("use a private recovery socket")
			}
			err = db.replayRetirements(os.Stdin)
		}
		if err != nil {
			log.Fatal(err)
		}
		return
	}
	// Founder creation can precede the first server start with site settings.
	if *lang != "" || *founder == "" {
		initial := locale(*lang)
		if initial == "" {
			initial = english
		}
		if err := db.initLanguage(initial); err != nil {
			log.Fatal(err)
		}
	}
	if *zone != "" || *founder == "" {
		if *zone == "" {
			*zone = "UTC"
		}
		if err := db.initTimeZone(*zone); err != nil {
			log.Fatal(err)
		}
	}
	if err := db.upgrade(ledgerUpgrade); err != nil {
		log.Fatal(err)
	}
	if *founder != "" {
		key, err := db.createFounder(strings.ToLower(*founder))
		if err != nil {
			log.Fatal(err)
		}
		fmt.Println(key)
		return
	}

	a, err := newApp(db, *origin)
	if err != nil {
		log.Fatal(err)
	}
	a.operator = os.Getenv("MZ_PRIVACY_OPERATOR")
	a.Controller = os.Getenv("MZ_PRIVACY_CONTROLLER")
	a.Confirmed = os.Getenv("MZ_PRIVACY_CONFIRMED") == "1"
	if a.operator != "" && !username.MatchString(a.operator) {
		log.Fatal("invalid privacy operator")
	}
	a.mirror = os.Getenv("MZ_ERASURE_MIRROR") == "1"
	if endpoint := os.Getenv("MZ_CHAT_REDIS"); endpoint != "" {
		a.room = &chatRoom{pool: pool(endpoint)}
		defer a.room.pool.Close()
	} else if *demo {
		a.room = &chatRoom{pool: db.primary}
	}
	a.proxy = *proxy
	a.Required = *required
	a.Reports = *reports
	if *demo {
		if err := db.seed(); err != nil {
			log.Fatal(err)
		}
	} else {
		a.model, err = configuredModerator()
		if err != nil {
			log.Fatal(err)
		}
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	// Only the live motion streams need to end early. Let HTTP drain moves,
	// chat messages and all other in-flight requests normally.
	a.watchCtx = ctx
	listener, err := listen(*addr)
	if err != nil {
		log.Fatal(err)
	}
	if !*demo {
		token := os.Getenv("MZ_TELEGRAM_TOKEN")
		if path := os.Getenv("MZ_TELEGRAM_TOKEN_FILE"); path != "" {
			data, err := os.ReadFile(path)
			if err != nil || len(strings.TrimSpace(string(data))) == 0 || token != "" {
				log.Fatal("configure a single readable, nonempty Telegram token source")
			}
			token = strings.TrimSpace(string(data))
		}
		if token != "" {
			a.bot = newTelegram(token)
			a.bot.operator = os.Getenv("MZ_BACKUP_OPERATOR")
			go a.pollTelegram(ctx)
		}
	}
	// Convert any pre-hold proposals before accepting requests.
	if _, err := db.run(communities, "adopt", time.Now().Unix()); err != nil {
		log.Fatal(err)
	}
	if err := db.upgrade(communityUpgrade, a.Required); err != nil {
		log.Fatal(err)
	}
	if err := db.upgrade(founderUpgrade); err != nil {
		log.Fatal(err)
	}
	if err := db.upgrade(creatorUpgrade); err != nil {
		log.Fatal(err)
	}
	if err := db.upgrade(directoryUpgrade, time.Now().Unix()-directoryLifetime); err != nil {
		log.Fatal(err)
	}
	if err := db.upgrade(subscriptionUpgrade); err != nil {
		log.Fatal(err)
	}
	if err := db.upgrade(inboxUpgrade); err != nil {
		log.Fatal(err)
	}
	if err := db.upgrade(commentUpgrade); err != nil {
		log.Fatal(err)
	}
	if err := db.upgrade(activityUpgrade); err != nil {
		log.Fatal(err)
	}
	if err := db.upgrade(homeUpgrade); err != nil {
		log.Fatal(err)
	}
	if err := db.upgrade(reviewUpgrade); err != nil {
		log.Fatal(err)
	}
	if err := db.upgrade(cardScopesUpgrade); err != nil {
		log.Fatal(err)
	}
	if err := db.upgrade(spentUpgrade); err != nil {
		log.Fatal(err)
	}
	if err := db.upgrade(earningsUpgrade, time.Now().Unix()); err != nil {
		log.Fatal(err)
	}
	if err := db.upgrade(profileCounts); err != nil {
		log.Fatal(err)
	}
	if err := db.upgradeDomains(); err != nil {
		log.Fatal(err)
	}
	// Existing installations have no record of earlier front pages.
	for offset := 0; ; offset += 32 {
		state, err := db.run(topStories, "seed", offset)
		if err != nil {
			log.Fatal(err)
		}
		if state == "done" {
			break
		}
	}
	if _, err := a.run(previewWork, "start"); err != nil {
		log.Fatal(err)
	}
	a.linkPool.jobs.Go(func() { a.maintainPreviews(ctx) })
	if a.room != nil {
		go a.maintainChat(ctx)
	}
	go a.maintain(ctx)
	srv := &http.Server{Handler: a, MaxHeaderBytes: 16 << 10,
		ReadHeaderTimeout: 4 * time.Second, ReadTimeout: 10 * time.Second,
		WriteTimeout: 15 * time.Second, IdleTimeout: 45 * time.Second}
	done := make(chan struct{})
	go func() {
		<-ctx.Done()
		deadline, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := srv.Shutdown(deadline); err != nil {
			log.Print(err)
		} else {
			a.linkPool.jobs.Wait()
		}
		close(done)
	}()
	log.Printf("Macchina Zero on %s (listening on %s)", a.origin, *addr)
	if err := srv.Serve(listener); err != http.ErrServerClosed {
		log.Fatal(err)
	}
	<-done
}
