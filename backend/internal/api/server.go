// Package api wires HTTP handlers for the public site and the admin panel.
package api

import (
	"context"
	"database/sql"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/sanedidi/unitedmfl/backend/internal/auth"
	"github.com/sanedidi/unitedmfl/backend/internal/config"
	"github.com/sanedidi/unitedmfl/backend/internal/httpx"
	"github.com/sanedidi/unitedmfl/backend/internal/live"
	"github.com/sanedidi/unitedmfl/backend/internal/sms"
	"github.com/sanedidi/unitedmfl/backend/internal/social"
)

// Server holds dependencies.
type Server struct {
	DB     *sql.DB
	Cfg    *config.Config
	Tokens *auth.Issuer
	Roles  *auth.Roles // editable roles and their pages
	Hub    *live.Hub

	web            *webNotifier
	loginLimiter   *httpx.RateLimiter
	contactLimiter *httpx.RateLimiter
	viewLimiter    *httpx.RateLimiter
	trackLimiter   *httpx.RateLimiter // site visitors: per visitor
	ai             aiJobs
	kit            *kitWorker
	stk            *stickerSvc // Telegram stickers from team logos
	wb             *wbSvc      // Wildberries store
	soc            *socialSvc  // Ijtimoiy tarmoqlar: Instagram, YouTube, TikTok
	leagueMu       sync.Mutex  // one league kit pass at a time
	sys            sysState    // dashboard «Server holati» (dashboard_system.go)

	// StaffNotice sends a Telegram message to the linked admin users whose role
	// has perm (set by main when the Live-pult bot runs); nil = no messages
	StaffNotice func(ctx context.Context, perm, text string)

	// match rules (match_rules.go): Live-pult signals, each sent once
	OnSignal func(MatchSignal)
	sig      signalLog
	reload   boardReload // remote reload of the stadium screens (board_reload.go)

	// team self-registration
	sms              sms.Sender
	regCreateLimiter *httpx.RateLimiter
	regSaveLimiter   *httpx.RateLimiter
	regOTPLimiter    *httpx.RateLimiter
	regUploadLimiter *httpx.RateLimiter

	// team cabinet (login + password)
	teamLoginLimiter  *httpx.RateLimiter
	teamSaveLimiter   *httpx.RateLimiter
	teamUploadLimiter *httpx.RateLimiter
}

func New(db *sql.DB, cfg *config.Config) *Server {
	return &Server{
		DB: db, Cfg: cfg,
		Tokens:       auth.NewIssuer(cfg.JWTSecret, cfg.AccessTTL),
		Roles:        auth.NewRoles(db),
		Hub:          live.NewHub(),
		web:          newWebNotifier(cfg.WebRevalidateURL, cfg.RevalidateSecret),
		loginLimiter: httpx.NewRateLimiter(10, 10*time.Minute),
		kit:          &kitWorker{wake: make(chan struct{}, 1), running: map[string]context.CancelFunc{}},
		stk:          newStickerSvc(stickerSecret(cfg)),
		wb:           newWBSvc(stickerSecret(cfg), cfg.WBAPIURL),
		soc: newSocialSvc(stickerSecret(cfg), social.Creds{IGAppID: cfg.InstagramAppID, IGAppSecret: cfg.InstagramAppSecret,
			GoogleID: cfg.GoogleClientID, GoogleSecret: cfg.GoogleClientSecret, TikTokKey: cfg.TikTokClientKey, TikTokSecret: cfg.TikTokClientSecret}, cfg.SocialAPIURL),
		contactLimiter: httpx.NewRateLimiter(5, 10*time.Minute),
		viewLimiter:    httpx.NewRateLimiter(1, 30*time.Minute), // one view per IP per article per 30 min
		trackLimiter:   httpx.NewRateLimiter(300, 10*time.Minute),

		sms:              newSMSSender(cfg.Env, cfg.EskizURL, cfg.EskizEmail, cfg.EskizPassword, cfg.EskizFrom),
		regCreateLimiter: httpx.NewRateLimiter(10, 10*time.Minute),
		regSaveLimiter:   httpx.NewRateLimiter(600, 10*time.Minute), // autosave
		regOTPLimiter:    httpx.NewRateLimiter(20, 10*time.Minute),
		regUploadLimiter: httpx.NewRateLimiter(120, 10*time.Minute),

		teamLoginLimiter:  httpx.NewRateLimiter(20, 10*time.Minute),
		teamSaveLimiter:   httpx.NewRateLimiter(600, 10*time.Minute), // autosave
		teamUploadLimiter: httpx.NewRateLimiter(120, 10*time.Minute),
	}
}

// stickerSecret: tests build Config by hand without SecretsKey.
func stickerSecret(cfg *config.Config) []byte {
	if len(cfg.SecretsKey) > 0 {
		return cfg.SecretsKey
	}
	return cfg.JWTSecret
}

func (s *Server) imagesDir() string    { return filepath.Join(s.Cfg.UploadDir, "images") }
func (s *Server) protocolsDir() string { return filepath.Join(s.Cfg.UploadDir, "protocols") }

// Routes builds the router.
func (s *Server) Routes() http.Handler {
	_ = os.MkdirAll(s.imagesDir(), 0o755)
	_ = os.MkdirAll(s.protocolsDir(), 0o750)
	_ = os.MkdirAll(s.videosDir(), 0o755)
	_ = os.MkdirAll(s.socialDir(), 0o755)

	r := chi.NewRouter()
	r.Use(httpx.Recover, httpx.Logger, httpx.SecurityHeaders, httpx.CORS(s.Cfg.CORSOrigins), httpx.Localize)

	r.Get("/healthz", s.health)
	r.Handle("/uploads/images/*", http.StripPrefix("/uploads/images/", noDirListing(http.FileServer(http.Dir(s.imagesDir())))))
	r.Handle(videoURLPrefix+"*", s.serveVideos())
	r.Handle(socialURLPrefix+"*", s.serveSocial()) // Instagram and TikTok download post files from here

	r.Route("/api/v1", func(r chi.Router) {
		// ---------- public site ----------
		r.Get("/seasons", s.listSeasons)
		r.Get("/teams", s.publicTeams)
		r.Get("/teams/{slug}", s.publicTeam)
		r.Get("/players", s.publicPlayers)
		r.Get("/players/{id}", s.publicPlayer)
		r.Get("/matches", s.publicMatches)
		r.Get("/matches/{id}", s.publicMatch)
		r.Get("/matches/{id}/protocol.pdf", s.publicProtocolPDF)
		r.Get("/formations", s.formations)
		r.Get("/standings", s.publicStandings)
		r.Get("/stats/leaders", s.publicLeaders)
		r.Get("/news", s.publicNews)
		r.Get("/news/{slug}", s.publicNewsItem)
		r.Post("/news/{slug}/view", s.newsView)
		r.Post("/track", s.track) // site visitors (views + heartbeat)
		r.Get("/banners", s.publicBanners)
		r.Get("/homepage", s.publicHomepage)
		r.Get("/homepage/preview", s.publicHomepagePreview)
		r.Get("/videos", s.publicVideos)
		r.Get("/partners", s.publicPartners)
		r.Get("/staff", s.publicStaff) // «Jamoamiz» page
		r.Get("/instagram", s.publicInstagram)
		r.Get("/social/oauth/{platform}/callback", s.socialCallback) // Ijtimoiy tarmoqlar: OAuth comes back here
		r.Get("/matches/{id}/social", s.publicMatchSocial)
		r.Get("/products", s.publicProducts)
		r.Get("/products/{slug}", s.publicProduct)
		r.Get("/sitemap", s.publicSitemap)
		r.With(s.contactLimiter.Middleware).Post("/contact", s.createContact)
		r.Get("/live/{id}", s.liveStream)
		// stadium big screen: matches of the day
		r.Get("/board", s.publicBoard)
		r.Get("/board/reload", s.publicBoardReload)
		s.mountRegistration(r)  // team self-registration site
		s.mountTeamCabinet(r)   // team cabinet on the same site (login + password)
		s.mountTicketsPublic(r) // match tickets: zones, checkout, order and ticket pages, payments

		// ---------- auth ----------
		r.With(s.loginLimiter.Middleware).Post("/auth/login", s.login)
		r.Post("/auth/refresh", s.refresh)
		r.Post("/auth/logout", s.logout)

		// ---------- admin ----------
		r.Route("/admin", func(r chi.Router) {
			r.Use(s.requireAuth)
			r.Get("/me", s.me)
			r.With(s.can(auth.PermDashboard)).Get("/dashboard", s.dashboard)
			// server resources and containers: for those who manage the admin users
			r.With(s.can(auth.PermUsers)).Get("/dashboard/system", s.systemStatus)
			r.With(s.can(auth.PermDashboard)).Get("/visitors", s.visitorStats)
			r.With(s.can(auth.PermDashboard)).Get("/visitors/online", s.visitorsOnline)
			r.With(s.can(auth.PermUploads)).Post("/uploads", s.uploadImage)
			s.mountAI(r) // any signed-in user may generate; connections and settings need PermAI
			s.mountLeagueKit(r)

			r.Group(func(r chi.Router) {
				r.Use(s.can(auth.PermMatchesRead))
				r.Get("/matches", s.adminMatches)
				r.Get("/matches/{id}", s.adminMatch)
				r.Get("/matches/{id}/lineups", s.getLineups)
				r.Get("/formations", s.formations)
				r.Get("/team-staff", s.crud(staffRes).list)
				r.Get("/matches/{id}/photos", s.listMatchPhotos)
			})
			r.With(s.can(auth.Key(auth.PermMatchesRead, auth.ActCreate))).Post("/matches", s.crud(matchesRes).create)
			r.With(s.can(auth.Key(auth.PermMatchesRead, auth.ActDelete))).Delete("/matches/{id}", s.crud(matchesRes).delete)
			r.Group(func(r chi.Router) { // lineups, photos and the match card are editing
				r.Use(s.can(auth.PermMatchesEdit))
				r.Patch("/matches/{id}", s.patchMatch)
				r.Put("/matches/{id}/lineups", s.putLineups)
				r.Put("/matches/{id}/lineups/{side}", s.putLineupSide)
				r.Post("/matches/{id}/lineups/publish", s.publishLineups)
				r.Delete("/matches/{id}/lineups/publish", s.unpublishLineups)
				r.Post("/matches/{id}/lineups/{side}/copy-last", s.copyLastLineup)
				r.Post("/matches/{id}/photos", s.uploadMatchPhoto)
				r.Put("/matches/{id}/photos/order", s.reorderMatchPhotos)
				r.Delete("/matches/{id}/photos", s.deleteMatchPhotos)
				r.Patch("/match-photos/{id}", s.patchMatchPhoto)
				r.Delete("/match-photos/{id}", s.deleteMatchPhoto)
			})
			r.Group(func(r chi.Router) {
				r.Use(s.can(auth.PermLive))
				r.Post("/board/reload", s.requestBoardReload)
				r.Post("/matches/{id}/period", s.setPeriod)
				r.Post("/matches/{id}/clock", s.matchClock)
				r.Post("/matches/{id}/cards/start", s.cardsStart)
				r.Put("/matches/{id}/cards", s.putCard)
				r.Post("/matches/{id}/cards/show", s.cardsShow)
				r.Post("/matches/{id}/cards/penalty", s.cardPenalty)
				r.Post("/matches/{id}/start-goals", s.startGoals)
				r.Post("/matches/{id}/red-ball", s.redBall)
				r.Post("/matches/{id}/media-penalty/start", s.mpStart)
				r.Post("/matches/{id}/media-penalty/kick", s.mpKick)
				r.Post("/matches/{id}/media-penalty/undo", s.mpUndo)
				r.Post("/matches/{id}/media-penalty/finish", s.mpFinish)
				r.Post("/matches/{id}/bullitality/start", s.bpStart)
				r.Post("/matches/{id}/bullitality/kick", s.bpKick)
				r.Post("/matches/{id}/bullitality/undo", s.bpUndo)
				r.Post("/matches/{id}/bullitality/finish", s.bpFinish)
				r.Post("/matches/{id}/events", s.addEvent)
				r.Patch("/matches/{id}/events/{eventID}", s.patchEvent)
				r.Delete("/matches/{id}/events/{eventID}", s.deleteEvent)
			})
			r.Group(func(r chi.Router) {
				r.Use(s.can(auth.PermProtocols))
				r.Get("/protocols", s.listProtocols)
				r.Post("/protocols", s.uploadProtocol)
				r.Get("/protocols/{id}", s.getProtocol)
				r.Get("/protocols/{id}/file", s.protocolFile)
				r.Put("/protocols/{id}/extracted", s.updateProtocolExtracted)
			})
			r.Group(func(r chi.Router) { // checking and applying a protocol is editing
				r.Use(s.can(edit(auth.PermProtocols)))
				r.Post("/protocols/{id}/rederive", s.rederiveProtocol)
				r.Post("/protocols/{id}/reprocess", s.reprocessProtocol)
				r.Post("/protocols/{id}/apply", s.applyProtocol)
				r.Post("/protocols/{id}/reject", s.rejectProtocol)
			})
			s.mountRegistrationAdmin(r)
			// Jamoalar, Guruhlar and O‘yinchilar are separate pages over shared data;
			// lineups (matches:edit) and the Live-pult read and add squad players too
			s.mountCRUDAny(r, "/teams", teamsRes, []string{auth.PermTeams, auth.PermGroups, auth.PermPlayers}, []string{auth.PermTeams})
			s.mountCRUDAny(r, "/groups", groupsRes, []string{auth.PermTeams, auth.PermGroups}, []string{auth.PermTeams, auth.PermGroups})
			r.With(s.canAny(auth.PermTeams, auth.PermGroups)).Put("/groups/{id}/teams", s.setGroupTeams)
			s.mountCRUDAny(r, "/players", playersRes,
				[]string{auth.PermTeams, auth.PermPlayers, auth.PermMatchesEdit, auth.PermLive},
				[]string{auth.PermTeams, auth.PermPlayers, auth.PermMatchesEdit})
			r.Group(func(r chi.Router) { // kits and staff are part of editing a team
				r.Use(s.canEdit(auth.PermTeams))
				s.mountKits(r)
				r.Post("/team-staff", s.crud(staffRes).create)
				r.Get("/team-staff/{id}", s.crud(staffRes).get)
				r.Patch("/team-staff/{id}", s.crud(staffRes).patch)
				r.Delete("/team-staff/{id}", s.crud(staffRes).delete)
			})
			s.mountCRUD(r, auth.PermSeasons, "/seasons", seasonsRes)
			s.mountCRUD(r, auth.PermSeasons, "/stages", stagesRes)
			s.mountCRUD(r, auth.PermStandings, "/standing-adjustments", adjustmentsRes)
			r.With(s.can(auth.PermStandings)).Get("/standings", s.publicStandings)
			s.mountCRUD(r, auth.PermNews, "/news", newsRes)
			s.mountCRUD(r, auth.PermBanners, "/banners", bannersRes)
			r.With(s.can(auth.PermBanners)).Put("/banners/order", s.reorderBanners)
			s.mountHomepage(r)
			s.mountPartners(r)
			s.mountStaff(r)    // Liga jamoasi
			s.mountStickers(r) // Telegram stickers from team logos
			s.mountMedia(r)    // Media reja: team Instagram plans
			s.mountSocial(r)   // Ijtimoiy tarmoqlar: posts to Instagram, YouTube, TikTok
			s.mountCRUD(r, auth.PermVideos, "/videos", videosRes)
			r.With(s.canAny(auth.Key(auth.PermVideos, auth.ActCreate), edit(auth.PermVideos))).Post("/video-uploads", s.uploadVideo)
			r.Group(func(r chi.Router) {
				r.Use(s.can(auth.PermInstagram))
				r.Get("/instagram", s.adminInstagram)
				r.Put("/instagram", s.connectInstagram)
				r.Delete("/instagram", s.disconnectInstagram)
				r.Post("/instagram/sync", s.syncInstagram)
				r.Patch("/instagram/posts/{id}", s.patchInstagramPost)
			})
			s.mountCRUD(r, auth.PermMerch, "/products", productsRes)
			// sizes are part of editing a product
			s.mountCRUDAny(r, "/product-variants", variantsRes, []string{auth.PermMerch}, []string{edit(auth.PermMerch)})
			s.mountWB(r)           // Wildberries store
			s.mountStadiums(r)     // stadium constructor (Stadionlar)
			s.mountTicketsAdmin(r) // Chiptalar: sales, orders, refunds, security
			s.mountScanner(r)      // gate scanner (nazoratchi)
			r.Group(func(r chi.Router) {
				r.Use(s.can(auth.PermRequests))
				r.Get("/requests", s.crud(requestsRes).list)
				r.Get("/requests/{id}", s.crud(requestsRes).get)
				r.Patch("/requests/{id}", s.crud(requestsRes).patch)
				r.Delete("/requests/{id}", s.crud(requestsRes).delete)
			})
			r.Group(func(r chi.Router) {
				r.Use(s.can(auth.PermUsers))
				r.Get("/users", s.listUsers)
				r.Post("/users", s.createUser)
				r.Patch("/users/{id}", s.patchUser)
				r.Delete("/users/{id}", s.deleteUser)
			})
			s.mountRoles(r) // Rollar va huquqlar
			r.With(s.can(auth.PermAudit)).Get("/audit", s.listAudit)
		})
	})
	return r
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	if err := s.DB.PingContext(r.Context()); err != nil {
		httpx.JSON(w, http.StatusServiceUnavailable, map[string]string{"status": "db_down"})
		return
	}
	httpx.JSON(w, 200, map[string]string{"status": "ok"})
}

func noDirListing(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "" || r.URL.Path[len(r.URL.Path)-1] == '/' {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		if strings.HasSuffix(r.URL.Path, ".svg") {
			// partner logos: an SVG opened directly must not run anything
			w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; sandbox")
		}
		h.ServeHTTP(w, r)
	})
}
