package main

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"teampages/internal/agenda"
	"teampages/internal/api"
	"teampages/internal/apikey"
	"teampages/internal/archive"
	"teampages/internal/audit"
	"teampages/internal/auth"
	"teampages/internal/automations"
	"teampages/internal/channels"
	"teampages/internal/config"
	"teampages/internal/content"
	"teampages/internal/dailyreport"
	"teampages/internal/db"
	"teampages/internal/digest"
	"teampages/internal/events"
	"teampages/internal/export"
	"teampages/internal/filetext"
	"teampages/internal/forges"
	"teampages/internal/glossary"
	"teampages/internal/goals"
	"teampages/internal/i18n"
	"teampages/internal/importer"
	"teampages/internal/live"
	"teampages/internal/live/dashboard"
	livedb "teampages/internal/live/db"
	"teampages/internal/live/design"
	"teampages/internal/live/doc"
	"teampages/internal/live/form"
	"teampages/internal/live/sheet"
	"teampages/internal/live/tasks"
	"teampages/internal/livedata"
	"teampages/internal/mcpserver"
	"teampages/internal/monitor"
	"teampages/internal/notify"
	"teampages/internal/notion"
	"teampages/internal/pages"
	"teampages/internal/pageviews"
	"teampages/internal/paths"
	"teampages/internal/push"
	"teampages/internal/ratelimit"
	"teampages/internal/search"
	"teampages/internal/semantic"
	"teampages/internal/teamevents"
	"teampages/internal/templates"
	"teampages/internal/thumbs"
	"teampages/internal/timechoice"
	"teampages/internal/timelog"
	"teampages/internal/timeoff"
	"teampages/internal/web"
	"teampages/internal/webhooks"
	"teampages/internal/workload"
)

const (
	readHeaderTimeout = 10 * time.Second
	// Read/write budgets fit a 31 MiB upload body at ~300 kbit/s; WriteTimeout also counts from the end of the headers.
	readTimeout      = 15 * time.Minute
	writeTimeout     = 16 * time.Minute
	idleTimeout      = 2 * time.Minute
	shutdownGrace    = 30 * time.Second
	maintenanceEvery = time.Hour
	wakeEvery        = time.Minute
	remindEvery      = 15 * time.Second
	goalsEvery       = 10 * time.Minute
	// Long enough for any reconnecting client to have seen the delete.
	tombstoneRetention = 30 * 24 * time.Hour
	chromeCheckTimeout = 30 * time.Second
	// One render takes at most 20 s; a leaked render token must not stay useful for long.
	renderTokenTTL = 2 * time.Minute
)

type app struct {
	handler http.Handler
	pages   *pages.Service
	store   *auth.Store
	live    *live.Store
	hub     *live.Hub
	// endStreams ends the MCP event streams.
	endStreams context.CancelFunc
	liveSrv    *live.Server
	thumbs     *thumbs.Service
	search     *search.Indexer
	export     *export.Service
	notify     *notify.Store
	// push is nil when no provider is configured.
	push       *push.Worker
	devices    *push.Store
	sessionTTL time.Duration
	mon        *monitor.Monitor
	channels   *channels.Service
	audit      *audit.Log
	backup     *archive.Checker
	views      *pageviews.Recorder
	notifier   *notify.Service
	digest     *digest.Service
	hooks      *webhooks.Service
	moves      *events.Moves
	autos      *automations.Service
	forges     *forges.Service
	semantic   *semantic.Service
	forms      *form.Service
	files      *filetext.Worker
	docTasks   *doc.TaskIndex
	meets      *teamevents.Service
	asks       *timechoice.Service
	reports    *dailyreport.Service
	goals      *goals.Service
	decisions  *doc.DecisionIndex
	paths      *paths.Service
}

// liveAccess gives the live routes page access and display names.
type liveAccess struct {
	*pages.Service
	users *auth.Store
}

func (a liveAccess) UserName(ctx context.Context, id int64) (string, error) {
	u, err := a.users.UserByID(ctx, id)
	return cmp.Or(u.Name, "Thành viên"), err
}

func (a liveAccess) IsAdmin(ctx context.Context, id int64) (bool, error) {
	u, err := a.users.UserByID(ctx, id)
	return u.IsAdmin, err
}

var pageKinds = []live.Kind{live.Board, sheet.Kind, design.Kind, doc.Kind, tasks.Kind, form.Kind, livedb.Kind, dashboard.Kind}

// newApp wires the services; a nil renderer disables thumbnail rendering.
func newApp(cfg config.Config, d *sql.DB, r thumbs.Renderer) (app, error) {
	store := auth.NewStore(d, cfg.AdminEmail, cfg.SessionTTL, time.Now)
	google, err := auth.NewGoogle(cfg, store)
	if err != nil {
		return app{}, err
	}
	kinds := pageKinds
	ps := pages.NewService(d, store, cfg.DataDir,
		pages.Limits{MaxFileBytes: cfg.MaxFileBytes, MaxVersionBytes: cfg.MaxVersionBytes, MaxFiles: cfg.MaxVersionFiles}, live.Markers(kinds), time.Now)
	ps.SetSeeds(live.Seeds(kinds))
	keys := apikey.NewService(d, store, time.Now)
	sealer, err := notion.NewSealer(cfg.SigningKey)
	if err != nil {
		return app{}, err
	}
	data := livedata.NewService(d, ps, notion.New(), sealer, time.Now)
	liveStore, hub := live.NewStore(d, time.Now), live.NewHub()
	bus := &events.Bus{}
	moves := events.NewMoves(bus, liveStore.Snapshot)
	if ids, err := ps.LivePageIDs(context.Background(), tasks.Kind.Name); err != nil {
		log.Printf("task moves: list boards: %v", err)
	} else if err := moves.Seed(context.Background(), ids); err != nil {
		log.Printf("task moves: seed: %v", err)
	}
	th := thumbs.NewService(cfg.DataDir, r, thumbFrameURL(cfg, ps))
	th.SetLive(liveThumbFrameURL(cfg, ps), thumbs.LiveEvery)
	mon := newMonitor(cfg, d, r)
	th.OnResult(mon.Recorder(monitor.KindThumbs))
	files := filetext.New(ps, th)
	ps.OnAttachmentAdded(files.Wake)
	ps.OnNewVersion(func(id string, v int, owner int64) {
		// A page that turned plain must not keep serving its old live image.
		if err := th.DropLive(id); err != nil {
			log.Printf("thumbs: %s: %v", id, err)
		}
		th.Enqueue(id, v, owner)
	})
	liveSrv := live.NewServer(liveStore, hub, liveAccess{ps, store}, cfg.SigningKey,
		kinds, time.Now)
	var dashboards *dashboard.Service
	dashboards = dashboard.NewService(liveSrv, func(key string) { refresh(hub, dashboards, key) }, liveAccess{ps, store}.UserName)
	shared := doc.NewShared(liveSrv, cfg.AppOrigin, func(host string, uid int64, sources []string) { dashboards.Watch(readerKey(host, uid), sources) })
	liveSrv.OnCompute(func(ctx context.Context, id, kind string, uid int64, public bool) (any, error) {
		if kind == doc.Kind.Name {
			return shared.Compute(ctx, id, uid, public)
		}
		return dashboards.Compute(ctx, id, kind, uid, public)
	})
	liveSrv.SetUserLang(func(ctx context.Context, id int64) (string, error) {
		u, err := store.UserByID(ctx, id)
		return u.Lang, err
	})
	forms := form.NewService(d, ps, store, liveSrv, liveStore, func(title string) []pages.File { return templates.Shell(sheet.Kind.Name, title, nil) }, time.Now)
	ps.OnNewLiveVersion(func(ctx context.Context, id string) {
		th.EnqueueLiveNow(id)
		forms.PageChanged(ctx, id)
	})
	liveSrv.OnCopied(copiedPage(time.Now))
	var autos *automations.Service
	liveSrv.OnFormSubmit(formEvents(bus, forms.Submit))
	liveSrv.OnFormFile(live.FormFileHandlers{Accepts: forms.AcceptsFile, Upload: forms.Upload, Drop: forms.DropFile})
	forms.OnResponse(func(id string, actor int64, a map[string]json.RawMessage) { autos.FormResponse(id, actor, a) })
	liveSrv.OnFormResult(func(ctx context.Context, uid int64, id string) (any, error) { return forms.OwnResult(ctx, uid, id) })
	forms.LinkFiles(cfg.AppOrigin)
	idx := search.NewIndexer(ps.SearchIndex(), searchRender(ps, liveStore, liveSrv.Kind), time.Now)
	assistant := newAI(cfg, d, sealer, searchRender(ps, liveStore, liveSrv.Kind))
	sem := newSemantic(d, assistant, ps, searchRender(ps, liveStore, liveSrv.Kind))
	sem.LocateBlocks(docBlockLocator(ps, liveStore))
	ps.OnAccessChange(func(id string) {
		hub.CloseAll(id)
		dashboards.Changed(id)
		sem.Changed(id)
	})
	ps.OnLock(lockChanged(hub, liveSrv, ps, forms))
	ps.OnIndex(func(id string) {
		idx.Enqueue(id)
		sem.Changed(id)
	})
	notes := notify.NewStore(d, time.Now)
	nt := notify.New(notes, ps, store)
	nt.ReadLive(liveStore.Snapshot)
	ps.OnComment(func(id string, u auth.User, c pages.Comment) {
		nt.PageComment(context.Background(), id, u, c.ID, c.Body)
		autos.Comment(id, u.ID, c.Body)
	})
	ps.OnShare(func(id string, u auth.User, email string) { nt.Share(context.Background(), id, u, email) })
	ps.OnAttachmentComment(func(id string, u auth.User, c pages.AttachmentComment, participants []int64) {
		nt.AttachmentComment(context.Background(), id, u, c.AttachmentID, c.Body, participants)
	})
	bus.Subscribe(func(ev events.Event) {
		if v, ok := ev.Data["version"].(int); ok && ev.Type == events.PageVersioned {
			go nt.Version(context.Background(), ev.PageID, ev.ActorID, v)
		}
	})
	ps.SetLive(liveSrv)
	ps.OnHandover(handedOver(nt, th, cfg.DataDir))
	ps.OnSubpageOpened(func(id, _ string, owner int64, actor auth.User) {
		nt.SubpageOpened(context.Background(), id, owner, actor.ID)
	})
	ps.OnBatch(func(b pages.Batch) { nt.Batch(context.Background(), b) })
	ps.OnAccessRequest(func(r pages.AccessRequest, owner int64) error {
		return nt.AccessRequest(context.Background(), r.PageID, owner, r.UserID, r.ID)
	})
	ps.OnRead(func(ev pages.ReadEvent) error {
		kind := notify.KindReadRequest
		if ev.Reminder {
			kind = notify.KindReadReminder
		}
		return nt.Read(context.Background(), kind, ev.PageID, ev.ActorID, ev.Users)
	})
	ps.OnReviewDay(func(id string, person int64) error {
		return nt.ReviewDay(context.Background(), id, person)
	})
	ps.OnRetentionWarning(func(id string, owner int64, at time.Time) {
		if err := nt.Retention(context.Background(), owner, id, at); err != nil {
			log.Printf("retention warning %s: %v", id, err)
		}
	})
	ps.OnReview(func(ev pages.ReviewEvent) {
		nt.Review(context.Background(), ev)
		reviewEvent(bus, ev)
	})
	ps.OnGuestComment(func(id string, c pages.Comment) {
		nt.GuestComment(context.Background(), id, "g"+strconv.FormatInt(c.ID, 10))
	})
	liveSrv.OnGuestComment(func(id, thread string) { nt.GuestComment(context.Background(), id, "t"+thread) })
	forms.OnApproval(func(ev form.ApprovalEvent) {
		nt.Approval(context.Background(), approvalKinds[ev.Kind], ev.PageID, ev.Request, ev.Status, ev.Actor, ev.Users)
		approvalEvent(bus, ev)
	})
	forms.OnStaleKey(func(id string, editors []auth.User) {
		for _, u := range editors {
			if _, err := nt.Automation(context.Background(), id, 0, []int64{u.ID}, i18n.Phrase(u.Lang, staleKeyNote)); err != nil {
				log.Printf("stale answer key %s: %v", id, err)
			}
		}
	})
	devices := push.NewStore(d, time.Now)
	senders, providers := newPush(cfg)
	var pw *push.Worker
	if len(senders) > 0 {
		pw = push.NewWorker(devices, senders, notes, ps, store)
	}
	chans := channels.New(d, sealer, ps, store, cfg.AppOrigin, time.Now)
	chans.OnResult(mon.Recorder(monitor.KindChannels))
	nt.OnNew(func(n []notify.Note) {
		if pw != nil {
			pw.Enqueue(n)
		}
		chans.Enqueue(n)
	})
	watchPush(mon, cfg, providers, pw)
	liveSrv.OnCommit(func(id, kind string, a live.Author, res live.Result) {
		idx.EnqueueLive(id)
		dashboards.Changed(id)
		sem.Changed(id)
		th.EnqueueLive(id)
		// Off the write lock: reading viewers and the thread must not stall every live writer.
		if (kind == design.Kind.Name || kind == live.Board.Name || kind == doc.Kind.Name || kind == tasks.Kind.Name || kind == livedb.Kind.Name) && len(res.Created) > 0 {
			go nt.LiveComments(context.Background(), id, a, res.Created)
			liveComments(autos, id, a, res.Created)
		}
		if kind == doc.Kind.Name && doc.SuggestedBy(res.Applied, a.ID) {
			go nt.Suggested(context.Background(), id, a)
		}
		if len(res.Assigned) > 0 {
			go nt.DocTasks(context.Background(), id, a, res.Assigned)
		}
		if kind == tasks.Kind.Name {
			moves.Committed(id, a, res.Applied)
			if a.ID == 0 {
				knowRepeated(context.Background(), nt, id, res.Applied)
			} else {
				go notifyAssignments(context.Background(), nt, liveStore, id, a, res.Applied)
			}
			recurAfter(liveSrv, ps, id, res.Applied)
		}
		if kind == form.Kind.Name {
			go forms.Committed(context.Background(), id, a, res)
		}
	})
	// A live version never has a versioned thumbnail, so falling back to live.jpg cannot shadow one.
	thumbPath := func(id string, v int) (string, bool) {
		if th.Has(id, v) {
			return thumbs.Path(cfg.DataDir, id, v), false
		}
		return thumbs.LivePath(cfg.DataDir, id), true
	}
	al := audit.New(d, time.Now)
	ps.OnAudit(auditEvents(bus, al.Record))
	store.OnAudit(al.Record)
	store.OnNewDevice(nt.NewDevice)
	store.OnSessionEnd(func() { liveSrv.CloseEnded(context.Background()) })
	liveSrv.SetSessions(store.SessionAlive)
	forms.OnAudit(al.Record)
	passkeys, err := auth.NewPasskeys(cfg, store)
	if err != nil {
		log.Printf("passkeys off: %v", err)
	} else {
		passkeys.OnAdd(nt.PasskeyAdded)
		passkeys.OnRemove(nt.PasskeyRemoved)
		passkeys.OnClone(nt.PasskeyCloned)
	}
	liveSrv.OnAudit(al.Record)
	polls := doc.NewPolls(d, store.AdminEmail(), cfg.AppOrigin, time.Now, hub, dashboards.Watching, liveSrv.Update)
	liveSrv.OnPolls(polls)
	pv := pageviews.New(d, time.Now)
	pv.OnDrop(func() { mon.Record(monitor.KindViews, monitor.ErrDropped) })
	pv.OnResult(mon.Recorder(monitor.KindViews))
	imp := importer.New(importer.Deps{Pages: ps, Live: liveSrv, AppOrigin: cfg.AppOrigin})
	exp := newExport(cfg, ps, liveSrv, r)
	exp.OnResult(mon.Recorder(monitor.KindExport))
	ds := newDigest(cfg, d, ps, store, notes, liveStore, mon)
	meets := teamevents.New(teamevents.Deps{DB: d, Pages: ps, Notify: notes, AdminEmail: store.AdminEmail(), Now: time.Now, Audit: al.Record, Push: func(n []notify.Note) {
		if pw != nil {
			pw.Enqueue(n)
		}
	}})
	hooks, cal := newHooks(cfg, d, ps, liveSrv, liveStore, store, sealer, bus, meets)
	autos = newAutomations(cfg, d, ps, liveSrv, store, nt, chans, hooks, bus)
	fg := newForges(cfg, d, ps, liveSrv, liveStore, sealer)
	team := templates.NewTeam(d, ps, liveSrv, time.Now)
	bk := newBackup(cfg, d, mon)
	off := timeoff.New(timeoff.Deps{DB: d, AdminEmail: store.AdminEmail(), Now: time.Now, Notify: notes, Audit: al.Record, Push: func(n []notify.Note) {
		if pw != nil {
			pw.Enqueue(n)
		}
	}})
	aims := goals.New(goals.Deps{DB: d, Pages: ps, Live: liveSrv, Notify: notes, AdminEmail: store.AdminEmail(), Now: func() time.Time { return time.Now().In(pages.LinkZone) }, Audit: al.Record, Push: func(n []notify.Note) {
		if pw != nil {
			pw.Enqueue(n)
		}
	}})
	asks := timechoice.New(timechoice.Deps{DB: d, Events: meets, TimeOff: off, Notify: notes, AdminEmail: store.AdminEmail(), Now: time.Now, Push: func(n []notify.Note) {
		if pw != nil {
			pw.Enqueue(n)
		}
	}})
	reports := dailyreport.New(dailyreport.Deps{DB: d, Events: meets, TimeOff: off, Pages: ps, Live: liveSrv, Notify: notes, AdminEmail: store.AdminEmail(), Now: time.Now, Push: func(n []notify.Note) {
		if pw != nil {
			pw.Enqueue(n)
		}
	}})
	reading := paths.New(paths.Deps{DB: d, Events: meets, Pages: ps, Notify: notes, AdminEmail: store.AdminEmail(), Now: func() time.Time { return time.Now().In(pages.LinkZone) }, Audit: al.Record, Push: func(n []notify.Note) {
		if pw != nil {
			pw.Enqueue(n)
		}
	}})
	load, docTasks := workload.New(d, store, off, time.Now), doc.NewTaskIndex(d)
	decided := doc.NewDecisionIndex(d, store.AdminEmail(), liveSrv)
	work := agenda.New(agenda.Deps{DB: d, Pages: ps, Live: liveSrv, Tasks: docTasks, Notify: notes, Forms: forms, Events: meets, TimeOff: off, Paths: reading, Now: time.Now})
	terms := glossary.New(d, ps, time.Now, al.Record)
	hours := timelog.New(timelog.Deps{DB: d, Live: liveSrv, People: load.People, Now: time.Now})
	serving, endStreams := context.WithCancel(context.Background())
	handler := web.NewServer(web.Deps{
		Cfg: cfg, Auth: store, Google: google, Logins: auth.Providers(cfg, store), Keys: keys, Pages: ps,
		Content: content.NewHandler(cfg.SigningKey, ps.FileOnDisk, thumbPath, data, liveSrv, ps.PublicGenValid, time.Now, content.WithAttachments(ps), content.WithFormFiles(forms), content.WithSeeds(live.Seeds(kinds)), content.WithLateFiles(lateFiles(store, ps)),
			content.WithUserLang(func(ctx context.Context, id int64) (string, error) {
				u, err := store.UserByID(ctx, id)
				return u.Lang, err
			}), content.WithUserTheme(func(ctx context.Context, id int64) (string, error) {
				u, err := store.UserByID(ctx, id)
				return u.Theme, err
			})),
		MCP: mcpserver.New(keys, ps, data, liveSrv, exp, notes, store, cfg.AppOrigin, mcpserver.WithDone(serving), mcpserver.WithImporter(imp), mcpserver.WithGoals(aims), mcpserver.WithDecisions(decided), mcpserver.WithWebhooks(hooks, cal), mcpserver.WithTeamTemplates(team), mcpserver.WithAutomations(autos), mcpserver.WithForms(forms), mcpserver.WithAgenda(work), mcpserver.WithPolls(polls), mcpserver.WithGlossary(terms), mcpserver.WithEvents(meets), mcpserver.WithTimeChoices(asks), mcpserver.WithDailyReports(reports), mcpserver.WithTimeOff(off), mcpserver.WithTimeLog(hours), mcpserver.WithPaths(reading)),
		API: api.New(api.Deps{Cfg: cfg, Auth: store, Keys: keys, Pages: ps, Live: liveSrv, Thumbs: th, Export: exp, Notify: notes,
			Devices: devices, Push: providers, Import: imp, Webhooks: hooks, Calendar: cal, Automations: autos, Forms: forms, Workload: load, Agenda: work, Glossary: terms, Goals: aims, Decisions: decided, Events: meets, Times: asks, Reports: reports, TimeOff: off, Hours: hours, Paths: reading}),
		Import:     imp,
		Data:       data,
		Hub:        hub,
		Live:       liveSrv,
		LiveLabels: live.Labels(kinds),
		Thumbs:     th,
		Export:     exp,
		Notify:     notes,
		Monitor:    mon,
		Backups:    bk,
		Channels:   chans,
		Audit:      al,
		ZipExport:  archive.NewExporter(d, archive.PageSource(ps, liveSrv), archive.MaxExportBytes, time.Now),
		Views:      pv,
		AI:         assistant,
		Semantic:   sem,
		SiteText:   siteText(ps, liveStore, liveSrv.Kind),
		Digest:     ds,
		Webhooks:   hooks,
		Calendar:   cal,

		Passkeys:      passkeys,
		TeamTemplates: team,
		Automations:   autos,
		Forges:        fg,
		Forms:         forms,
		Workload:      load,
		Agenda:        work,
		Glossary:      terms,
		Events:        meets,
		Times:         asks,
		Reports:       reports,
		TimeOff:       off,
		Hours:         hours,
		Goals:         aims,
		Decisions:     decided,
		Paths:         reading,
	})
	return app{handler, ps, store, liveStore, hub, endStreams, liveSrv, th, idx, exp, notes, pw, devices, cfg.SessionTTL, mon, chans, al, bk, pv, nt, ds, hooks, moves, autos, fg, sem, forms, files, docTasks, meets, asks, reports, aims, decided, reading}, nil
}

// newPush builds a sender per device platform from the configured key files; a provider that fails to load is logged and left off.
func newPush(cfg config.Config) (map[string]push.Sender, []string) {
	senders := map[string]push.Sender{}
	var on []string
	for _, p := range cfg.PushProviders() {
		s, err := loadSender(cfg, p)
		if err != nil {
			log.Printf("push %s disabled: %v", p, err)
			continue
		}
		log.Printf("push %s enabled", p)
		on = append(on, p)
		senders[p] = s
		if p == "apns" {
			senders["apns_sandbox"] = s
		}
	}
	return senders, on
}

func loadSender(cfg config.Config, provider string) (push.Sender, error) {
	if provider == "fcm" {
		b, err := os.ReadFile(cfg.FCMCredentials)
		if err != nil {
			return nil, err
		}
		return push.NewFCM(b)
	}
	b, err := os.ReadFile(cfg.APNSKey)
	if err != nil {
		return nil, err
	}
	return push.NewAPNs(b, cfg.APNSKeyID, cfg.APNSTeamID, cfg.APNSTopic)
}

// searchRender gives the indexer a page's title and text: files for plain pages, records for live ones.
func searchRender(ps *pages.Service, ls *live.Store, kind func(string) (live.Kind, bool)) search.Render {
	return func(ctx context.Context, id string) (string, string, bool, error) {
		doc, err := ps.IndexDoc(ctx, id)
		if errors.Is(err, pages.ErrNotFound) {
			return "", "", false, nil
		}
		if err != nil {
			return "", "", false, err
		}
		k, ok := kind(doc.LiveKind)
		if doc.LiveKind == "" || !ok || k.Text == nil {
			return doc.Title, live.JoinText([]string{doc.Body, doc.Comments, doc.Meta}), true, ps.SetRefs(ctx, id, doc.Refs)
		}
		seq, recs, err := ls.Snapshot(ctx, id)
		if err != nil {
			return "", "", false, err
		}
		if seq == 0 && k.ParseSeed != nil {
			// Never opened, so never seeded: read the seed file without committing it.
			if recs, err = seedRecords(ps.FileOnDisk(id, doc.Version, k.SeedFile), k); err != nil {
				return "", "", false, err
			}
		}
		parts := []string{k.Text(recs), doc.Comments, doc.Meta}
		if k.Name == live.Board.Name {
			parts = append(parts, boardCommentText(recs))
		}
		return doc.Title, live.JoinText(parts), true, ps.SetRefs(ctx, id, append(doc.Refs, live.RecordRefs(recs)...))
	}
}

// seedRecords turns a seed file's set ops into records; a missing file gives none.
func seedRecords(path string, k live.Kind) ([]live.Record, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	ops, err := k.ParseSeed(b)
	if err != nil {
		log.Printf("search: seed %s: %v", path, err)
		return nil, nil // a bad seed still indexes the title
	}
	recs := make([]live.Record, 0, len(ops))
	for _, o := range ops {
		if o.Op == "set" {
			recs = append(recs, live.Record{Coll: o.Coll, ID: o.ID, Data: o.Data})
		}
	}
	return recs, nil
}

// startSearch runs the index worker, drops orphan rows and queues unindexed pages until ctx ends; wait returns once the worker stops.
func startSearch(ctx context.Context, a app) (wait func()) {
	done := make(chan struct{})
	go func() { a.search.Run(ctx); close(done) }()
	semDone := make(chan struct{})
	go func() { a.semantic.Run(ctx); close(semDone) }()
	filesDone := make(chan struct{})
	go func() { a.files.Run(ctx); close(filesDone) }()
	go func() {
		if _, err := a.pages.DeleteOrphanIndexRows(ctx); err != nil {
			log.Printf("search orphans: %v", err)
		}
		ids, err := a.pages.UnindexedPageIDs(ctx)
		if err != nil {
			log.Printf("search backfill: %v", err)
			return
		}
		for _, id := range ids {
			a.search.Enqueue(id)
		}
	}()
	return func() { <-done; <-semDone; <-filesDone }
}

// signFrame signs the current version for Chrome if owner can open it; plain gets a no-user token so leaked page JS cannot act as the owner.
func signFrame(ctx context.Context, cfg config.Config, ps *pages.Service, id string, owner int64) (pages.Page, string, error) {
	p, err := ps.Access(ctx, owner, id)
	if err != nil {
		return pages.Page{}, "", err
	}
	t := content.Token{PageID: id, Version: p.CurrentVersion, Exp: time.Now().Add(renderTokenTTL), Shell: ps.ShellVersion(id, p.CurrentVersion)}
	if p.LiveKind != "" {
		t.Render, t.RenderFor = true, owner
	}
	return p, content.URL(cfg.ContentOrigin, content.Sign(cfg.SigningKey, t), "index.html"), nil
}

// thumbFrameURL signs a plain page's frame URL; "" unless the owner can still open the page and version is current, so no error page is captured.
func thumbFrameURL(cfg config.Config, ps *pages.Service) func(ctx context.Context, pageID string, version int, ownerID int64) string {
	return func(ctx context.Context, id string, version int, ownerID int64) string {
		p, u, err := signFrame(ctx, cfg, ps, id, ownerID)
		if err != nil {
			if !errors.Is(err, pages.ErrNotFound) && ctx.Err() == nil {
				log.Printf("thumbs: access %s: %v", id, err)
			}
			return ""
		}
		if p.CurrentVersion != version || p.LiveKind != "" {
			return ""
		}
		return u
	}
}

// liveThumbFrameURL signs a render token for a live page's current version; "" unless the page is live and its owner can still open it.
func liveThumbFrameURL(cfg config.Config, ps *pages.Service) func(ctx context.Context, pageID string) string {
	return func(ctx context.Context, id string) string {
		owner, _, err := ps.OwnerVersion(ctx, id)
		var p pages.Page
		var u string
		if err == nil {
			p, u, err = signFrame(ctx, cfg, ps, id, owner)
		}
		if err != nil {
			if !errors.Is(err, pages.ErrNotFound) && ctx.Err() == nil {
				log.Printf("thumbs: live access %s: %v", id, err)
			}
			return ""
		}
		if p.LiveKind == "" {
			return ""
		}
		return u
	}
}

// newExport builds the export service; r without Capture (nil when Chrome is off) turns export off.
func newExport(cfg config.Config, ps *pages.Service, ls *live.Server, r thumbs.Renderer) *export.Service {
	c, _ := r.(thumbs.Capturer)
	return export.New(c, export.Deps{
		Access: ps.Access,
		Design: func(ctx context.Context, uid int64, id string) ([]live.Record, error) {
			v, err := ls.View(ctx, uid, id, design.Kind.Name)
			return v.Records, err
		},
		Sign: func(ctx context.Context, p pages.Page) (string, error) {
			_, u, err := signFrame(ctx, cfg, ps, p.ID, p.OwnerID)
			return u, err
		},
	})
}

// newRenderer starts the guard proxy and checks Chrome with profiles under tmpDir; it returns nil when thumbnails are off or Chrome cannot run.
func newRenderer(ctx context.Context, bin, tmpDir string) (thumbs.Renderer, func()) {
	if bin == "" {
		return nil, func() {}
	}
	// MkdirAll keeps an existing dir's mode, so tighten it explicitly.
	if err := errors.Join(os.MkdirAll(tmpDir, 0o700), os.Chmod(tmpDir, 0o700)); err != nil {
		log.Printf("thumbnails disabled: %v", err)
		return nil, func() {}
	}
	removeStaleProfiles(tmpDir)
	proxy, err := thumbs.NewProxy(nil)
	if err != nil {
		log.Printf("thumbnails disabled: %v", err)
		return nil, func() {}
	}
	closeProxy := func() {
		if err := proxy.Close(); err != nil {
			log.Printf("close thumbnail proxy: %v", err)
		}
	}
	c := thumbs.NewChrome(bin, tmpDir, proxy.Addr())
	cctx, cancel := context.WithTimeout(ctx, chromeCheckTimeout)
	defer cancel()
	if err := c.Check(cctx); err != nil {
		log.Printf("thumbnails disabled: %v", err)
		closeProxy()
		return nil, func() {}
	}
	log.Print("thumbnails enabled")
	return c, closeProxy
}

// removeStaleProfiles deletes Chrome profiles left behind by a crash or kill.
func removeStaleProfiles(tmpDir string) {
	stale, err := filepath.Glob(filepath.Join(tmpDir, "chrome-*"))
	if err != nil {
		log.Printf("thumbs: list stale profiles: %v", err)
		return
	}
	for _, dir := range stale {
		if err := os.RemoveAll(dir); err != nil {
			log.Printf("thumbs: remove stale profile: %v", err)
		}
	}
}

// startThumbs runs the render worker and queues missing thumbnails, both until ctx ends.
func startThumbs(ctx context.Context, a app) {
	a.thumbs.RemoveStaleTemp()
	go a.thumbs.Run(ctx)
	go backfill(ctx, a.pages, a.thumbs)
}

func backfill(ctx context.Context, ps *pages.Service, th *thumbs.Service) {
	targets, err := ps.ThumbTargets(ctx)
	if err != nil {
		log.Printf("thumbnail backfill: %v", err)
		return
	}
	for _, t := range targets {
		// Both are no-ops when the file already exists.
		if t.LiveKind != "" {
			th.BackfillLive(t.ID)
		} else {
			th.Enqueue(t.ID, t.Version, t.OwnerID)
		}
	}
}

// maintain purges old trash, sessions, notifications and push devices, and compacts sheets, designs and board comments; errors are only logged.
func maintain(ctx context.Context, a app, now time.Time, retention time.Duration) {
	a.mon.CheckDisk()
	if n, err := a.pages.PurgeTrash(ctx, now.Add(-a.pages.TrashRetention(ctx, retention))); err != nil {
		log.Printf("purge trash: %v", err)
	} else if n > 0 {
		log.Printf("purged %d trashed pages", n)
	}
	if w, n, err := a.pages.ApplyRetention(ctx); err != nil {
		log.Printf("workspace retention: %v", err)
	} else if w+n > 0 {
		log.Printf("workspace retention: warned %d, trashed %d", w, n)
	}
	if _, err := a.store.PurgeExpiredSessions(ctx); err != nil {
		log.Printf("purge sessions: %v", err)
	}
	if _, err := a.live.PurgeTombstones(ctx, now.Add(-tombstoneRetention)); err != nil {
		log.Printf("purge tombstones: %v", err)
	}
	if err := a.docTasks.Purge(ctx, now.Add(-tombstoneRetention)); err != nil {
		log.Printf("purge document tasks: %v", err)
	}
	if err := a.decisions.Purge(ctx, now.Add(-tombstoneRetention)); err != nil {
		log.Printf("purge decisions: %v", err)
	}
	if err := a.reports.Purge(ctx); err != nil {
		log.Printf("purge daily reports: %v", err)
	}
	if _, err := a.live.PurgeOpIDs(ctx, now.Add(-live.OpIDTTL)); err != nil {
		log.Printf("purge op ids: %v", err)
	}
	if _, err := a.live.PurgeDrafts(ctx, now.Add(-live.DraftTTL)); err != nil {
		log.Printf("purge drafts: %v", err)
	}
	if err := a.notify.Purge(ctx); err != nil {
		log.Printf("purge notifications: %v", err)
	}
	if err := a.pages.PurgeAccessRequests(ctx); err != nil {
		log.Printf("purge access requests: %v", err)
	}
	if _, err := a.devices.PurgeStale(ctx, now.Add(-a.sessionTTL)); err != nil {
		log.Printf("purge push devices: %v", err)
	}
	if _, err := a.audit.Purge(ctx, now); err != nil {
		log.Printf("purge audit log: %v", err)
	}
	if err := a.views.Purge(ctx, now); err != nil {
		log.Printf("purge page views: %v", err)
	}
	if err := a.forms.SweepFiles(ctx); err != nil {
		log.Printf("sweep form files: %v", err)
	}
	if err := a.autos.Purge(ctx, now); err != nil {
		log.Printf("purge automation runs: %v", err)
	}
	backupIfDue(ctx, a, now)
	a.backup.Watch(now)
	remindDue(ctx, a, now)
	a.digest.Start(ctx, now)
	compacts := []struct {
		kind    string
		compact func(context.Context, *live.Server, string, time.Time) (int64, error)
	}{{sheet.Kind.Name, sheet.Compact}, {design.Kind.Name, design.Compact}, {live.Board.Name, live.CompactBoard}, {doc.Kind.Name, doc.Compact}, {tasks.Kind.Name, tasks.Compact}, {livedb.Kind.Name, livedb.Compact}}
	for _, c := range compacts {
		ids, err := a.pages.LivePageIDs(ctx, c.kind)
		if err != nil {
			log.Printf("list %s pages: %v", c.kind, err)
		}
		for _, id := range ids {
			if _, err := c.compact(ctx, a.liveSrv, id, now); err != nil {
				log.Printf("compact %s %s: %v", c.kind, id, err)
			}
		}
	}
}

func wakeSnoozed(ctx context.Context, a app) {
	if woke, err := a.notify.Wake(ctx); err != nil {
		log.Printf("wake snoozed notifications: %v", err)
	} else if a.push != nil {
		a.push.Enqueue(woke)
	}
}

func fireReminders(ctx context.Context, a app) {
	if fired, err := a.notify.FireReminders(ctx); err != nil {
		log.Printf("send reminders: %v", err)
	} else if a.push != nil {
		a.push.Enqueue(fired)
	}
	if err := a.meets.SendReminders(ctx); err != nil {
		log.Printf("send event reminders: %v", err)
	}
	if err := a.asks.SendReminders(ctx); err != nil {
		log.Printf("send meeting time reminders: %v", err)
	}
	if err := a.paths.SendReminders(ctx); err != nil {
		log.Printf("send reading path reminders: %v", err)
	}
	if err := a.reports.Run(ctx); err != nil {
		log.Printf("ask for daily reports: %v", err)
	}
}

func runGoals(ctx context.Context, a app) {
	if err := a.goals.Run(ctx); err != nil {
		log.Printf("goals: %v", err)
	}
}

func sweepAccessRequests(ctx context.Context, a app) {
	if err := a.pages.SweepAccessRequests(ctx); err != nil {
		log.Printf("sweep access requests: %v", err)
	}
}

func sweepReads(ctx context.Context, a app) {
	if err := a.pages.SweepReads(ctx); err != nil {
		log.Printf("sweep read requests: %v", err)
	}
	if err := a.pages.SweepFreshness(ctx); err != nil {
		log.Printf("sweep review days: %v", err)
	}
}

func maintainLoop(ctx context.Context, a app, retention time.Duration) {
	t := time.NewTicker(maintenanceEvery)
	defer t.Stop()
	go every(ctx, wakeEvery, func() {
		wakeSnoozed(ctx, a)
		sweepAccessRequests(ctx, a)
		sweepReads(ctx, a)
	})
	go every(ctx, remindEvery, func() { fireReminders(ctx, a) })
	go every(ctx, goalsEvery, func() { runGoals(ctx, a) })
	for {
		maintain(ctx, a, time.Now(), retention)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func every(ctx context.Context, gap time.Duration, do func()) {
	t := time.NewTicker(gap)
	defer t.Stop()
	for {
		do()
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func main() {
	if err := run(); err != nil {
		log.Printf("fatal: %v", err)
		os.Exit(1)
	}
}

// lateFiles allows a page that is still open its files once its content token expired, while the member stays signed in with access.
func lateFiles(store *auth.Store, ps *pages.Service) func(context.Context, content.Token) bool {
	return func(ctx context.Context, tok content.Token) bool {
		alive, err := store.SessionAlive(ctx, tok.Session)
		if err != nil || !alive {
			return false
		}
		_, err = ps.Access(ctx, tok.UserID, tok.PageID)
		return err == nil
	}
}

func run() error {
	cfg, err := config.Load(os.Getenv)
	if err != nil {
		return err
	}
	ratelimit.SetTrustedProxies(cfg.TrustedProxies)
	if err := os.MkdirAll(cfg.DataDir, 0o700); err != nil {
		return err
	}
	d, err := db.Open(filepath.Join(cfg.DataDir, "app.db"))
	if err != nil {
		return err
	}
	defer d.Close()

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	renderer, closeProxy := newRenderer(ctx, cfg.Chrome, cfg.ChromeTmp)
	defer closeProxy()
	a, err := newApp(cfg, d, renderer)
	if err != nil {
		return err
	}
	cleanExit, err := markRun(cfg.DataDir, a.mon)
	if err != nil {
		return err
	}
	mcpserver.OnInternalError = func(tool string) { a.mon.ServerError("MCP "+tool, http.StatusInternalServerError) }
	exitedCleanly, serving := false, false
	defer func() {
		if exitedCleanly || !serving {
			cleanExit()
		}
	}()
	closeDebug, err := startDebug(cfg.DebugAddr, d)
	if err != nil {
		return err
	}
	defer closeDebug()
	go maintainLoop(ctx, a, cfg.TrashRetention)

	srv := &http.Server{Addr: cfg.ListenAddr, Handler: a.handler, ReadHeaderTimeout: readHeaderTimeout,
		ReadTimeout: readTimeout, WriteTimeout: writeTimeout, IdleTimeout: idleTimeout}
	srv.RegisterOnShutdown(a.hub.Shutdown)
	srv.RegisterOnShutdown(a.endStreams)
	ln, err := net.Listen("tcp", cfg.ListenAddr)
	if err != nil {
		return err
	}
	errc := make(chan error, 1)
	serving = true
	go func() { errc <- srv.Serve(ln) }()
	waitSearch := startSearch(ctx, a)
	go indexDocTasks(ctx, a)
	go every(ctx, decisionsEvery, func() { indexDecisions(ctx, a) })
	pushDone := make(chan struct{})
	go func() {
		if a.push != nil {
			a.push.Run(ctx)
		}
		close(pushDone)
	}()
	chansDone := make(chan struct{})
	go func() {
		a.channels.Run(ctx)
		close(chansDone)
	}()
	hooksDone := make(chan struct{})
	go func() {
		a.hooks.Run(ctx)
		close(hooksDone)
	}()
	movesDone := make(chan struct{})
	go func() {
		a.moves.Run(ctx)
		close(movesDone)
	}()
	autosDone := make(chan struct{})
	go func() {
		a.autos.Run(ctx)
		close(autosDone)
	}()
	forgesDone := make(chan struct{})
	go func() {
		a.forges.Run(ctx)
		close(forgesDone)
	}()
	formsDone := make(chan struct{})
	go func() {
		a.forms.Run(ctx)
		close(formsDone)
	}()
	checksDone := make(chan struct{})
	go func() {
		a.backup.Work(ctx)
		close(checksDone)
	}()
	viewsDone := make(chan struct{})
	go func() {
		a.views.Run(ctx, pageviews.FlushEvery)
		close(viewsDone)
	}()
	// The workers write to the DB, so they must stop before the deferred d.Close; stop also covers a Serve error.
	defer func() {
		stop()
		waitSearch()
		<-pushDone
		<-chansDone
		<-viewsDone
		<-hooksDone
		<-movesDone
		<-autosDone
		<-forgesDone
		<-checksDone
		<-formsDone
		a.digest.Wait()
	}()
	// Renders load pages through this server, so they start only once it accepts connections.
	if renderer != nil {
		startThumbs(ctx, a)
	}
	log.Printf("listening on %s (app %s, content %s)", cfg.ListenAddr, cfg.AppOrigin, cfg.ContentOrigin)

	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	log.Print("shutting down")
	sctx, cancel := context.WithTimeout(context.Background(), shutdownGrace)
	defer cancel()
	if err := srv.Shutdown(sctx); err != nil {
		log.Printf("shutdown: %v; closing open connections", err)
		srv.Close()
	}
	exitedCleanly = true
	return nil
}
