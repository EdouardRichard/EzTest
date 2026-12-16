package server

import (
	"context"
	"errors"
	"net/http"
	"reflect"

	agentapp "github.com/EdouardRichard/EzTest/backend/internal/agent/application"
	agentapi "github.com/EdouardRichard/EzTest/backend/internal/agent/interfaces/httpapi"
	"github.com/EdouardRichard/EzTest/backend/internal/audit/application"
	"github.com/EdouardRichard/EzTest/backend/internal/audit/interfaces/httpapi"
	chainapi "github.com/EdouardRichard/EzTest/backend/internal/chain/interfaces/httpapi"
	codeintelapi "github.com/EdouardRichard/EzTest/backend/internal/codeintel/interfaces/httpapi"
	"github.com/EdouardRichard/EzTest/backend/internal/config"
	deliveryapi "github.com/EdouardRichard/EzTest/backend/internal/delivery/interfaces/httpapi"
	designapp "github.com/EdouardRichard/EzTest/backend/internal/design/application"
	designapi "github.com/EdouardRichard/EzTest/backend/internal/design/interfaces/httpapi"
	"github.com/EdouardRichard/EzTest/backend/internal/eventing/application"
	"github.com/EdouardRichard/EzTest/backend/internal/eventing/interfaces/httpapi"
	executionhttp "github.com/EdouardRichard/EzTest/backend/internal/execution/interfaces/httpapi"
	"github.com/EdouardRichard/EzTest/backend/internal/identity/application"
	"github.com/EdouardRichard/EzTest/backend/internal/identity/interfaces/httpapi"
	knowledgeapi "github.com/EdouardRichard/EzTest/backend/internal/knowledge/interfaces/httpapi"
	"github.com/EdouardRichard/EzTest/backend/internal/llm/application"
	"github.com/EdouardRichard/EzTest/backend/internal/llm/interfaces/httpapi"
	orchestrationapi "github.com/EdouardRichard/EzTest/backend/internal/orchestration/interfaces/httpapi"
	"github.com/EdouardRichard/EzTest/backend/internal/platform"
	"github.com/EdouardRichard/EzTest/backend/internal/platform/load"
	qualityapi "github.com/EdouardRichard/EzTest/backend/internal/quality/interfaces/httpapi"
	"github.com/EdouardRichard/EzTest/backend/internal/resource/application"
	"github.com/EdouardRichard/EzTest/backend/internal/resource/interfaces/httpapi"
	searchapi "github.com/EdouardRichard/EzTest/backend/internal/search/interfaces/httpapi"
	"github.com/EdouardRichard/EzTest/backend/internal/settings/application"
	"github.com/EdouardRichard/EzTest/backend/internal/settings/interfaces/httpapi"
	"github.com/EdouardRichard/EzTest/backend/internal/storage/application"
	"github.com/EdouardRichard/EzTest/backend/internal/storage/interfaces/httpapi"
	"github.com/EdouardRichard/EzTest/backend/internal/version/application"
	"github.com/EdouardRichard/EzTest/backend/internal/version/interfaces/httpapi"
	workspaceapi "github.com/EdouardRichard/EzTest/backend/internal/workspace/interfaces/httpapi"
	"github.com/jackc/pgx/v5/pgxpool"
)

// CodeIntelHandlers groups the P5 code-intelligence HTTP surfaces. The
// composition root builds it only when the codeintel context is wired; a nil
// group keeps a P0-P4 deployment unchanged.
type CodeIntelHandlers struct {
	Index     *codeintelapi.Handler
	Anchors   *codeintelapi.AnchorHandler
	Reviews   *codeintelapi.ReviewHandler
	Impact    *codeintelapi.ImpactHandler
	Proposals *codeintelapi.ProposalHandler
}

// Deps is the fully constructed application surface the HTTP layer exposes.
type Deps struct {
	Config        config.Config
	Pool          *pgxpool.Pool
	Version       string
	Settings      *settingsapp.Service
	Identity      *identityapp.Service
	Audit         *auditapp.Service
	Events        *eventingapp.Service
	Storage       *storageapp.Service
	LLM           *llmapp.Service
	Resource      *resourceapp.Service
	Versions      *versionapp.Service
	Requirements  *versionapp.RequirementService
	Conversations *versionapp.ConversationService
	// Stage is the v0.22 orchestrated stage service (spec §5.3/R-B4-1). It is
	// the only writer of version.stage the HTTP layer may use; nil leaves the
	// stage routes unmounted. The v0.22 task report/Task 37 switch this field
	// from the legacy *StageMachine so no handler can bypass the gate checks.
	Stage StageService
	// W0 v0.22 handler services. They are optional in degraded assemblies (the
	// route is still mounted and answers 503); the production composition root
	// always supplies them. Narrow interfaces keep the contract testable.
	Plans         versionapi.PlanService
	Facts         versionapi.FactArbitrationService
	Handoffs      versionapi.HandoffService
	Attachments   *versionapp.AttachmentService
	Extraction    versionapi.ExtractionService
	TeamRoom      *agentapp.TeamRoom
	DesignGraph   *designapp.GraphService
	DesignExports *designapp.ExportService
	DesignStarter versionapp.DesignStarter
	// DesignJudgments is the T16 judgment application surface (override +
	// read report). Optional: nil leaves the two judgment routes failing
	// closed (503) instead of mounting a broken handler; the composition root
	// always supplies it (T13's *designapp.JudgmentService).
	DesignJudgments *designapp.JudgmentService
	Execution       *executionhttp.Handler
	// P4 delivery/chain/closure surfaces. They are optional (nil keeps a
	// P0-P3 deployment unchanged) and are always mounted behind the bearer
	// authentication middleware.
	Delivery     *deliveryapi.Handler
	Chain        *chainapi.Handler
	Closure      *versionapp.ClosureService
	VersionClose *versionapp.VersionCloseService
	// Waivers is the two-level admin waiver surface (v0.2.4-G SC-G11). Optional:
	// nil leaves the waiver routes unmounted; the composition root always wires
	// it. The routes are admin-gated (Q7=A).
	Waivers *versionapp.WaiverService
	// P5 code-intelligence surface. It is optional and is always mounted behind
	// the bearer authentication middleware.
	CodeIntel *CodeIntelHandlers
	// P6 quality/search/todos/global read surfaces. Optional; nil keeps a
	// P0-P5 deployment unchanged.
	ReadModel *ReadModelHandlers
	// P7 knowledge/orchestration/GC surfaces. Optional; nil keeps a P0-P6
	// deployment unchanged and the internal executor push routes are mounted
	// whenever the execution handler exists (the token middleware fails closed
	// without a settings service).
	ControlPlane *ControlPlaneHandlers
	// Jobs is the optional 0.2.1 job control surface (cancel/retry). Nil leaves
	// both the direct and the version-scoped routes unmounted.
	Jobs *agentapi.JobControlHandler
	// ContextPackets is the optional 0.2.1 cache-first context_packet read port
	// (Task 48). The route is always mounted behind the admin gate; a nil reader
	// answers 503 instead of exposing a working endpoint or panicking.
	ContextPackets agentapi.ContextPacketReader
	// Load counts in-flight API requests for drain/rolling-upgrade observability
	// (P8). Nil disables the counter.
	Load *load.Counter
}

// ControlPlaneHandlers groups the optional P7 HTTP surfaces. The readiness probe is
// registered by the orchestration handler itself (public), knowledge and GC
// carry their own middleware classes, and the internal executor push routes are
// mounted from the execution handler in registerControlPlaneRoutes.
type ControlPlaneHandlers struct {
	Knowledge     *knowledgeapi.Handler
	Orchestration *orchestrationapi.Handler
	GC            *storageapi.GCHandler
}

// ReadModelHandlers groups the P6 read-model HTTP surfaces. Agent Center handlers are
// added by the Agent Center wiring once that context lands.
type ReadModelHandlers struct {
	Quality     *qualityapi.Handler
	Search      *searchapi.Handler
	Todos       *workspaceapi.Handler
	Global      *deliveryapi.GlobalHandler
	AgentCenter *agentapi.AgentCenterHandler
	Profiles    *agentapi.ProfileHandler
	// Skills is the optional admin skill-library surface (v0.2.4-C). Nil
	// leaves the /api/skills routes unmounted.
	Skills *agentapi.SkillHandler
	// VersionRead is the 0.2.1 version-scoped read surface (facts, plan items
	// and work items). Nil leaves those routes unmounted so a P0-P5
	// deployment keeps its route table.
	VersionRead *versionapi.VersionReadHandler
}

// New assembles the HTTP middleware chain and every P0 route.
func New(deps Deps) http.Handler {
	deps = normalizeDeps(deps)
	mux := http.NewServeMux()

	executorURL := ""
	if deps.Settings != nil {
		executorURL, _ = deps.Settings.String(context.Background(), "execution.executor_url")
	}
	health := &Health{
		Version:        deps.Version,
		SettingsLoaded: true,
		ExecutorURL:    executorURL,
	}
	if deps.Pool != nil {
		health.DB = deps.Pool
	}
	health.Register(mux)

	authn := identityAuthenticator{svc: deps.Identity}
	authenticated := RequireAuth(authn)
	admin := RequireAdmin(authn)

	identityapi.New(deps.Identity).Register(mux, authenticated, admin)
	registerSettingsRoutes(mux, admin, settingsapi.New(deps.Settings))
	registerAuditRoutes(mux, admin, auditapi.New(deps.Audit))
	registerLLMRoutes(mux, authenticated, admin, llmapi.New(deps.LLM))
	registerContentRoutes(mux, authenticated, storageapi.New(deps.Storage))
	registerEventRoutes(mux, authenticated, eventingapi.New(deps.Events))
	registerResourceRoutes(mux, authenticated, admin, resourceapi.New(deps.Resource))
	versionHandler := versionapi.New(deps.Versions, versionapi.WithVersionReopener(deps.VersionClose))
	// Legacy hard-gate confirm/reject routes keep their handler interface but are
	// routed through the v0.22 StageService via the adapter; the new
	// request/block/pause routes use the same service directly (Task 37).
	var stageAdapter *stageHTTPAdapter
	if deps.Stage != nil {
		stageAdapter = newStageHTTPAdapter(deps)
	}
	requirementOptions := []versionapi.RequirementHandlerOption{
		versionapi.WithRequirementReopener(deps.Closure),
		versionapi.WithRequirementClosures(deps.Closure),
	}
	// Task 78: confirming requirements through the real UI API must advance a
	// clarifying version to requirement_review instead of leaving it stuck.
	if stageAdapter != nil {
		requirementOptions = append(requirementOptions,
			versionapi.WithRequirementStageConverger(stageAdapter))
	}
	requirementHandler := versionapi.NewRequirementHandler(deps.Requirements, requirementOptions...)
	registerVersionRoutes(mux, authenticated, versionHandler)
	registerRequirementRoutes(mux, authenticated, requirementHandler)
	var stageHandler *versionapi.StageHandler
	if stageAdapter != nil {
		stageHandler = versionapi.NewStageHandler(stageAdapter)
		stageHandler.SetStageWorkflow(deps.Stage)
	}
	registerStageRoutes(mux, authenticated, stageHandler)
	conversationHandler := versionapi.NewConversationHandler(deps.Conversations, deps.DesignStarter)
	if deps.Stage != nil {
		conversationHandler.SetStageReader(deps.Stage)
	}
	registerConversationRoutes(mux, authenticated, conversationHandler)
	versionapi.RegisterMessageParts(mux, authenticated, versionapi.NewMessagePartsHandler(deps.Conversations))
	registerTeamRoomRoutes(mux, authenticated, agentapi.NewTeamRoom(deps.TeamRoom, versionExistence{deps.Versions}))
	designHandler := designapi.New(deps.DesignGraph, deps.DesignExports)
	if deps.Stage != nil {
		designHandler.SetStageReader(deps.Stage)
	}
	if deps.DesignJudgments != nil {
		designHandler.SetJudgmentService(deps.DesignJudgments)
	}
	registerDesignRoutes(mux, authenticated, admin, designHandler)
	registerExecutionRoutes(mux, authenticated, admin, deps.Execution)
	registerW0Routes(mux, authenticated, deps)
	registerVersionReopenRoutes(mux, authenticated, versionHandler, requirementHandler)
	if deps.Waivers != nil {
		versionapi.RegisterWaiverRoutes(mux, admin, versionapi.NewWaiverHandler(deps.Waivers))
	}
	registerDeliveryRoutes(mux, authenticated, deps.Delivery)
	registerChainRoutes(mux, authenticated, deps.Chain)
	registerCodeIntelRoutes(mux, authenticated, deps.CodeIntel)
	registerReadModelRoutes(mux, authenticated, admin, deps.ReadModel)
	registerControlPlaneRoutes(mux, authenticated, admin, deps.Execution, deps.Settings, deps.ControlPlane)
	registerJobRoutes(mux, authenticated, deps.Jobs)
	registerContextPacketRoutes(mux, admin, deps.ContextPackets)

	var chain http.Handler = mux
	if deps.Settings != nil {
		chain = RateLimit(deps.Settings)(chain)
	}
	// CORS must wrap the rate limiter so a 429 (written before the wrapped mux
	// runs) still carries Access-Control-Allow-Origin; otherwise browsers see a
	// network error instead of the frozen rate_limited envelope.
	chain = CORS(deps.Config)(chain)
	chain = TrackInflight(deps.Load)(chain)
	return RequestID(Recover(Logging(chain)))
}

// isTypedNil reports whether an optional dependency is nil or an interface
// holding a typed nil pointer. Without this check a typed-nil service would
// pass a handler's `svc == nil` guard and then panic (or return the wrong
// status) when its nil receiver is used.
func isTypedNil(value any) bool {
	if value == nil {
		return true
	}
	reflected := reflect.ValueOf(value)
	switch reflected.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Ptr, reflect.Slice:
		return reflected.IsNil()
	default:
		return false
	}
}

// normalizeDeps clears typed-nil optional interface dependencies so the W0
// handlers answer their documented typed 503 instead of panicking on a nil
// receiver. Pointer-struct dependencies already compare to nil directly;
// clearing the interfaces is what makes the degraded assembly safe.
func normalizeDeps(deps Deps) Deps {
	if isTypedNil(deps.Stage) {
		deps.Stage = nil
	}
	if isTypedNil(deps.Plans) {
		deps.Plans = nil
	}
	if isTypedNil(deps.Facts) {
		deps.Facts = nil
	}
	if isTypedNil(deps.Handoffs) {
		deps.Handoffs = nil
	}
	if isTypedNil(deps.Extraction) {
		deps.Extraction = nil
	}
	if isTypedNil(deps.DesignStarter) {
		deps.DesignStarter = nil
	}
	if isTypedNil(deps.ContextPackets) {
		deps.ContextPackets = nil
	}
	return deps
}

// registerControlPlaneRoutes mounts the optional P7 surfaces: knowledge, orchestration
// (including the public GET /api/health/ready probe), storage GC admin routes
// and the internal executor push endpoints. Nil handlers keep the route table
// of a P0-P6 deployment unchanged. The internal routes need only the execution
// handler; a nil settings service makes InternalTokenAuth fail closed (401)
// instead of exposing them.
func registerControlPlaneRoutes(
	mux *http.ServeMux,
	authenticated, admin func(http.Handler) http.Handler,
	execution *executionhttp.Handler,
	settings *settingsapp.Service,
	h *ControlPlaneHandlers,
) {
	if h != nil {
		if h.Knowledge != nil {
			knowledgeapi.RegisterRoutes(mux, authenticated, admin, h.Knowledge)
			// 0.2.1 structured search is a login-only read surface; it is
			// mounted explicitly so it never inherits the admin middleware.
			h.Knowledge.RegisterSearch(mux, authenticated)
		}
		if h.Orchestration != nil {
			orchestrationapi.RegisterRoutes(mux, authenticated, admin, h.Orchestration)
		}
		if h.GC != nil {
			storageapi.RegisterGCRoutes(mux, admin, h.GC)
		}
	}
	if execution != nil {
		var tokenAuth func(http.Handler) http.Handler
		if settings != nil {
			tokenAuth = executionhttp.InternalTokenAuth(settings)
		}
		executionhttp.RegisterInternalRoutes(mux, tokenAuth, execution)
	}
}

// registerReadModelRoutes mounts the optional P6 read-model surfaces. A nil handler
// keeps the route table identical to a P0-P5 deployment.
func registerReadModelRoutes(mux *http.ServeMux, authenticated, admin func(http.Handler) http.Handler, h *ReadModelHandlers) {
	if h == nil {
		return
	}
	if h.Quality != nil {
		qualityapi.RegisterRoutes(mux, authenticated, admin, h.Quality)
	}
	if h.Search != nil {
		searchapi.RegisterRoutes(mux, authenticated, h.Search)
	}
	if h.Todos != nil {
		workspaceapi.RegisterRoutes(mux, authenticated, h.Todos)
	}
	if h.Global != nil {
		deliveryapi.RegisterGlobal(mux, authenticated, h.Global)
	}
	if h.AgentCenter != nil {
		agentapi.RegisterAgentCenterRoutes(mux, authenticated, h.AgentCenter)
	}
	if h.Profiles != nil {
		agentapi.RegisterProfileRoutes(mux, admin, h.Profiles)
	}
	if h.Skills != nil {
		agentapi.RegisterSkillRoutes(mux, admin, h.Skills)
	}
	if h.VersionRead != nil {
		versionapi.RegisterVersionReadRoutes(mux, authenticated, h.VersionRead)
	}
}

// registerJobRoutes mounts the optional 0.2.1 job control API (cancel/retry).
// A nil handler keeps the route table of a deployment without job control
// unchanged.
func registerJobRoutes(mux *http.ServeMux, authenticated func(http.Handler) http.Handler, h *agentapi.JobControlHandler) {
	if h == nil {
		return
	}
	h.Register(mux, authenticated)
}

// registerContextPacketRoutes mounts the 0.2.1 cache-first context_packet read
// API (Task 48). The packet contains the stable system-prompt prefix and the
// replayed transcript, so the route is mounted behind the admin gate (Task 14's
// handler is admin-only as well; spec R9). The handler is always constructed:
// an unwired reader answers 503 instead of panicking, so a deployment whose
// composition root has not supplied the version-latest reader never exposes a
// broken 200.
func registerContextPacketRoutes(mux *http.ServeMux, admin func(http.Handler) http.Handler, reader agentapi.ContextPacketReader) {
	agentapi.RegisterContextPacketRoutes(mux, admin, agentapi.NewContextPacketHandler(reader))
}

type identityAuthenticator struct {
	svc *identityapp.Service
}

// versionExistence adapts the version application service to the agent team
// room handler's local Exists port; missing versions become 404, other errors
// propagate.
type versionExistence struct {
	svc *versionapp.Service
}

func (v versionExistence) Exists(ctx context.Context, id int64) (bool, error) {
	if v.svc == nil {
		return false, platform.NewError(http.StatusInternalServerError, "internal", "version service is not configured")
	}
	_, err := v.svc.Get(ctx, id)
	if err == nil {
		return true, nil
	}
	var apiErr *platform.Error
	if errors.As(err, &apiErr) && apiErr.Code == "not_found" {
		return false, nil
	}
	return false, err
}

func (a identityAuthenticator) Authenticate(ctx context.Context, token string) (platform.Actor, error) {
	user, err := a.svc.Authenticate(ctx, token)
	if err != nil {
		return platform.Actor{}, err
	}
	return platform.Actor{ID: user.ID, Role: string(user.Role)}, nil
}

func registerSettingsRoutes(mux *http.ServeMux, admin func(http.Handler) http.Handler, h *settingsapi.Handler) {
	mux.Handle("GET /api/admin/settings", admin(http.HandlerFunc(h.List)))
	mux.Handle("GET /api/admin/settings/revisions", admin(http.HandlerFunc(h.Revisions)))
	mux.Handle("GET /api/admin/settings/{key}", admin(http.HandlerFunc(h.Get)))
	mux.Handle("PATCH /api/admin/settings/{key}", admin(http.HandlerFunc(h.Update)))
}

func registerAuditRoutes(mux *http.ServeMux, admin func(http.Handler) http.Handler, h *auditapi.Handler) {
	mux.Handle("GET /api/admin/audit-logs", admin(http.HandlerFunc(h.List)))
}

func registerLLMRoutes(mux *http.ServeMux, authenticated, admin func(http.Handler) http.Handler, h *llmapi.Handler) {
	// The public catalog backs the conversation model selector; it is readable
	// by any logged-in user and never exposes credentials (spec §9.1).
	mux.Handle("GET /api/llm/models", authenticated(http.HandlerFunc(h.ListPublicModels)))
	mux.Handle("GET /api/admin/llm/configs", admin(http.HandlerFunc(h.ListConfigs)))
	mux.Handle("POST /api/admin/llm/configs", admin(http.HandlerFunc(h.CreateConfig)))
	mux.Handle("GET /api/admin/llm/configs/{id}", admin(http.HandlerFunc(h.GetConfig)))
	mux.Handle("PATCH /api/admin/llm/configs/{id}", admin(http.HandlerFunc(h.UpdateConfig)))
	mux.Handle("DELETE /api/admin/llm/configs/{id}", admin(http.HandlerFunc(h.DeleteConfig)))
	mux.Handle("POST /api/admin/llm/configs/{id}/test", admin(http.HandlerFunc(h.TestConfig)))
	mux.Handle("POST /api/admin/llm/configs/{id}/refresh-models", admin(http.HandlerFunc(h.RefreshModels)))
	mux.Handle("POST /api/admin/llm/configs/{id}/models", admin(http.HandlerFunc(h.AddModel)))
	mux.Handle("POST /api/admin/llm/configs/{id}/models/{modelId}/reset-params", admin(http.HandlerFunc(h.ResetModelParams)))
	mux.Handle("POST /api/admin/llm/configs/{id}/models/{modelId}/probe", admin(http.HandlerFunc(h.ProbeModel)))
	mux.Handle("PATCH /api/admin/llm/configs/{id}/models/{modelId}", admin(http.HandlerFunc(h.UpdateModel)))
	mux.Handle("DELETE /api/admin/llm/configs/{id}/models/{modelId}", admin(http.HandlerFunc(h.DeleteModel)))
	mux.Handle("GET /api/admin/llm/models", admin(http.HandlerFunc(h.ListModels)))
}

func registerContentRoutes(mux *http.ServeMux, authenticated func(http.Handler) http.Handler, h *storageapi.Handler) {
	mux.Handle("POST /api/content", authenticated(http.HandlerFunc(h.Upload)))
	mux.Handle("GET /api/content/{sha256}", authenticated(http.HandlerFunc(h.Download)))
}

func registerEventRoutes(mux *http.ServeMux, authenticated func(http.Handler) http.Handler, h *eventingapi.Handler) {
	mux.Handle("GET /api/events", authenticated(http.HandlerFunc(h.Snapshot)))
	mux.Handle("GET /api/stream", authenticated(http.HandlerFunc(h.Stream)))
}

func registerVersionRoutes(mux *http.ServeMux, authenticated func(http.Handler) http.Handler, h *versionapi.Handler) {
	mux.Handle("GET /api/versions", authenticated(http.HandlerFunc(h.List)))
	mux.Handle("POST /api/versions", authenticated(http.HandlerFunc(h.Create)))
	mux.Handle("GET /api/versions/{id}", authenticated(http.HandlerFunc(h.Get)))
	mux.Handle("PATCH /api/versions/{id}", authenticated(http.HandlerFunc(h.Update)))
}

func registerRequirementRoutes(mux *http.ServeMux, authenticated func(http.Handler) http.Handler, h *versionapi.RequirementHandler) {
	mux.Handle("GET /api/versions/{id}/requirements", authenticated(http.HandlerFunc(h.List)))
	mux.Handle("POST /api/versions/{id}/requirements", authenticated(http.HandlerFunc(h.Create)))
	mux.Handle("POST /api/versions/{id}/requirements/confirmations", authenticated(http.HandlerFunc(h.BatchConfirm)))
	mux.Handle("POST /api/versions/{id}/requirements/dedupe", authenticated(http.HandlerFunc(h.Dedupe)))
	mux.Handle("POST /api/versions/{id}/requirements/merge", authenticated(http.HandlerFunc(h.Merge)))
	mux.Handle("GET /api/versions/{id}/requirements/{rid}", authenticated(http.HandlerFunc(h.Get)))
	mux.Handle("PATCH /api/versions/{id}/requirements/{rid}", authenticated(http.HandlerFunc(h.Update)))
	mux.Handle("DELETE /api/versions/{id}/requirements/{rid}", authenticated(http.HandlerFunc(h.Delete)))
	mux.Handle("POST /api/versions/{id}/requirements/{rid}/confirmations", authenticated(http.HandlerFunc(h.Confirm)))
	mux.Handle("POST /api/versions/{id}/requirements/{rid}/rollback", authenticated(http.HandlerFunc(h.Rollback)))
	mux.Handle("GET /api/versions/{id}/requirements/{rid}/relations", authenticated(http.HandlerFunc(h.ListRelations)))
}

// registerStageRoutes mounts the deterministic version stage-machine API: the
// stage read, the two user-only hard gates and the gate reject (legacy
// contract) plus the v0.22 request/advance/block/unblock/pause/resume writes.
// A nil handler keeps the route table of a deployment without the stage machine
// unchanged.
func registerStageRoutes(mux *http.ServeMux, authenticated func(http.Handler) http.Handler, h *versionapi.StageHandler) {
	if h == nil {
		return
	}
	mux.Handle("GET /api/versions/{id}/stage", authenticated(http.HandlerFunc(h.Get)))
	mux.Handle("POST /api/versions/{id}/stage/confirm-requirements", authenticated(http.HandlerFunc(h.ConfirmRequirements)))
	mux.Handle("POST /api/versions/{id}/stage/confirm-cases", authenticated(http.HandlerFunc(h.ConfirmCases)))
	mux.Handle("POST /api/versions/{id}/stage/reject", authenticated(http.HandlerFunc(h.Reject)))
	mux.Handle("POST /api/versions/{id}/stage/request", authenticated(http.HandlerFunc(h.Request)))
	mux.Handle("POST /api/versions/{id}/stage/advance", authenticated(http.HandlerFunc(h.Advance)))
	mux.Handle("POST /api/versions/{id}/stage/block", authenticated(http.HandlerFunc(h.Block)))
	mux.Handle("POST /api/versions/{id}/stage/unblock", authenticated(http.HandlerFunc(h.Unblock)))
	mux.Handle("POST /api/versions/{id}/stage/pause", authenticated(http.HandlerFunc(h.Pause)))
	mux.Handle("POST /api/versions/{id}/stage/resume", authenticated(http.HandlerFunc(h.Resume)))
}

func registerConversationRoutes(mux *http.ServeMux, authenticated func(http.Handler) http.Handler, h *versionapi.ConversationHandler) {
	mux.Handle("GET /api/versions/{id}/conversations", authenticated(http.HandlerFunc(h.List)))
	mux.Handle("POST /api/versions/{id}/conversations", authenticated(http.HandlerFunc(h.Create)))
	mux.Handle("GET /api/versions/{id}/conversations/{cid}", authenticated(http.HandlerFunc(h.Get)))
	mux.Handle("PATCH /api/versions/{id}/conversations/{cid}", authenticated(http.HandlerFunc(h.UpdateModel)))
	mux.Handle("GET /api/versions/{id}/conversations/{cid}/messages", authenticated(http.HandlerFunc(h.Messages)))
	mux.Handle("POST /api/versions/{id}/conversations/{cid}/messages", authenticated(http.HandlerFunc(h.PostMessage)))
}

func registerTeamRoomRoutes(mux *http.ServeMux, authenticated func(http.Handler) http.Handler, h *agentapi.TeamRoomHandler) {
	mux.Handle("GET /api/versions/{id}/team-rooms/{team}", authenticated(http.HandlerFunc(h.Read)))
}

// registerDesignRoutes mounts the P2 design graph/confirmation/export API
// plus the T16 judgment override (admin-only) and read-report routes.
func registerDesignRoutes(mux *http.ServeMux, authenticated, admin func(http.Handler) http.Handler, h *designapi.Handler) {
	mux.Handle("GET /api/versions/{id}/design/graph", authenticated(http.HandlerFunc(h.ReadGraph)))
	mux.Handle("GET /api/versions/{id}/design/overview", authenticated(http.HandlerFunc(h.Overview)))
	mux.Handle("GET /api/versions/{id}/design/cases/{caseId}", authenticated(http.HandlerFunc(h.GetCase)))
	mux.Handle("POST /api/versions/{id}/design/confirmations", authenticated(http.HandlerFunc(h.Confirm)))
	// T16: override is an admin management action (spec SC-E5); the judgment
	// read report matches the graph/case read visibility (admin or user).
	mux.Handle("POST /api/versions/{id}/design/judgments/{caseId}/override", admin(http.HandlerFunc(h.OverrideJudgment)))
	mux.Handle("GET /api/versions/{id}/design/judgments", authenticated(http.HandlerFunc(h.ListJudgments)))
	// W2-11 R-EX-6/API-41: rollback one auto-confirmed discovery case revision.
	mux.Handle("POST /api/versions/{id}/case-versions/{caseVersionId}/rollback", authenticated(http.HandlerFunc(h.RollbackCaseVersion)))
	mux.Handle("POST /api/versions/{id}/exports", authenticated(http.HandlerFunc(h.CreateExport)))
	mux.Handle("GET /api/versions/{id}/exports", authenticated(http.HandlerFunc(h.ListExports)))
	mux.Handle("GET /api/exports/{exportId}", authenticated(http.HandlerFunc(h.GetExport)))
	mux.Handle("GET /api/exports/{exportId}/download", authenticated(http.HandlerFunc(h.DownloadExport)))
}

func registerResourceRoutes(mux *http.ServeMux, authenticated, admin func(http.Handler) http.Handler, h *resourceapi.Handler) {
	// v0.2.4-B inverted the hierarchy: environments are top-level, SUTs belong to
	// an environment, and pages/APIs/databases belong to a SUT.
	mux.Handle("GET /api/resources/catalog", authenticated(http.HandlerFunc(h.Catalog)))

	// Environments (top-level).
	mux.Handle("GET /api/resources/environments", authenticated(http.HandlerFunc(h.ListEnvironments)))
	mux.Handle("POST /api/resources/environments", admin(http.HandlerFunc(h.CreateEnvironment)))
	mux.Handle("GET /api/resources/environments/{id}", authenticated(http.HandlerFunc(h.GetEnvironment)))
	mux.Handle("PATCH /api/resources/environments/{id}", admin(http.HandlerFunc(h.UpdateEnvironment)))
	mux.Handle("DELETE /api/resources/environments/{id}", admin(http.HandlerFunc(h.DeleteEnvironment)))

	// SUTs: created under an environment, listed globally.
	mux.Handle("GET /api/resources/environments/{id}/suts", authenticated(http.HandlerFunc(h.ListEnvironmentSUTs)))
	mux.Handle("POST /api/resources/environments/{id}/suts", admin(http.HandlerFunc(h.CreateSUT)))
	mux.Handle("GET /api/resources/suts", authenticated(http.HandlerFunc(h.ListSUTs)))
	mux.Handle("GET /api/resources/suts/{id}", authenticated(http.HandlerFunc(h.GetSUT)))
	mux.Handle("PATCH /api/resources/suts/{id}", admin(http.HandlerFunc(h.UpdateSUT)))
	mux.Handle("DELETE /api/resources/suts/{id}", admin(http.HandlerFunc(h.DeleteSUT)))
	// R-B4: the admin read path for the append-only sut_registration fact table.
	mux.Handle("GET /api/resources/suts/{id}/registrations", admin(http.HandlerFunc(h.ListSUTRegistrations)))
	// R-B4/R-F1 (v0.2.4-F): the admin post-hoc audit/reject entry for an Agent-
	// registered SUT (proposed/approved → rejected).
	mux.Handle("POST /api/resources/suts/{id}/reject", admin(http.HandlerFunc(h.RejectSUT)))

	// Pages.
	mux.Handle("GET /api/resources/suts/{id}/pages", authenticated(http.HandlerFunc(h.ListPages)))
	mux.Handle("POST /api/resources/suts/{id}/pages", admin(http.HandlerFunc(h.CreatePage)))
	mux.Handle("POST /api/resources/suts/{id}/pages/import", admin(http.HandlerFunc(h.ImportPages)))
	mux.Handle("PATCH /api/resources/pages/{id}", admin(http.HandlerFunc(h.UpdatePage)))
	mux.Handle("DELETE /api/resources/pages/{id}", admin(http.HandlerFunc(h.DeletePage)))

	// APIs.
	mux.Handle("GET /api/resources/suts/{id}/apis", authenticated(http.HandlerFunc(h.ListAPIs)))
	mux.Handle("POST /api/resources/suts/{id}/apis", admin(http.HandlerFunc(h.CreateAPI)))
	mux.Handle("POST /api/resources/suts/{id}/apis/import", admin(http.HandlerFunc(h.ImportAPIs)))
	mux.Handle("PATCH /api/resources/apis/{id}", admin(http.HandlerFunc(h.UpdateAPI)))
	mux.Handle("DELETE /api/resources/apis/{id}", admin(http.HandlerFunc(h.DeleteAPI)))

	// Target databases.
	mux.Handle("GET /api/resources/suts/{id}/databases", authenticated(http.HandlerFunc(h.ListDatabases)))
	mux.Handle("POST /api/resources/suts/{id}/databases", admin(http.HandlerFunc(h.CreateDatabase)))
	mux.Handle("PATCH /api/resources/databases/{id}", admin(http.HandlerFunc(h.UpdateDatabase)))
	mux.Handle("DELETE /api/resources/databases/{id}", admin(http.HandlerFunc(h.DeleteDatabase)))

	// Test accounts: one global pool (v0.22 DB-15) with an optional SUT affinity.
	mux.Handle("GET /api/resources/accounts", authenticated(http.HandlerFunc(h.ListAccounts)))
	mux.Handle("POST /api/resources/accounts", admin(http.HandlerFunc(h.CreateAccount)))
	mux.Handle("PATCH /api/resources/accounts/{id}", admin(http.HandlerFunc(h.UpdateAccount)))
	mux.Handle("DELETE /api/resources/accounts/{id}", admin(http.HandlerFunc(h.DeleteAccount)))

	// Code repositories: any authenticated user, per D09/architecture.
	mux.Handle("GET /api/resources/code-repos", authenticated(http.HandlerFunc(h.ListRepositories)))
	mux.Handle("POST /api/resources/code-repos", authenticated(http.HandlerFunc(h.CreateRepository)))
	mux.Handle("GET /api/resources/code-repos/{id}", authenticated(http.HandlerFunc(h.GetRepository)))
	mux.Handle("PATCH /api/resources/code-repos/{id}", authenticated(http.HandlerFunc(h.UpdateRepository)))
	mux.Handle("DELETE /api/resources/code-repos/{id}", authenticated(http.HandlerFunc(h.DeleteRepository)))

	// P5 page/API proposal lifecycle (spec §4.2 #26-#29): the AI/code
	// candidate writers are open to logged-in users, confirmation/rejection is
	// admin-only.
	mux.Handle("POST /api/resources/pages/{pageId}/confirm", admin(http.HandlerFunc(h.ConfirmPage)))
	mux.Handle("POST /api/resources/pages/{pageId}/reject", admin(http.HandlerFunc(h.RejectPage)))
	mux.Handle("POST /api/resources/apis/{apiId}/confirm", admin(http.HandlerFunc(h.ConfirmAPI)))
	mux.Handle("POST /api/resources/apis/{apiId}/reject", admin(http.HandlerFunc(h.RejectAPI)))
}

// registerExecutionRoutes mounts the P3 execution API plus the v0.22 question
// routes (26 path items / 28 operations, spec §9.2 + v0.22 B §6). A nil handler
// keeps P0–P2 deployments unchanged.
func registerExecutionRoutes(mux *http.ServeMux, authenticated, admin func(http.Handler) http.Handler, h *executionhttp.Handler) {
	if h == nil {
		return
	}
	h.Register(mux, authenticated, admin)
}

// registerVersionReopenRoutes mounts the P4 version/requirement reopen endpoints.
// They are always registered (an unwired service answers 500) so the contract
// path is stable across deployments; the versions handler stays optional.
func registerVersionReopenRoutes(
	mux *http.ServeMux,
	authenticated func(http.Handler) http.Handler,
	versionHandler *versionapi.Handler,
	requirementHandler *versionapi.RequirementHandler,
) {
	if versionHandler == nil && requirementHandler == nil {
		return
	}
	if versionHandler != nil {
		mux.Handle("POST /api/versions/{versionId}/reopen", authenticated(http.HandlerFunc(versionHandler.Reopen)))
	}
	if requirementHandler != nil {
		mux.Handle("POST /api/versions/{versionId}/requirements/{requirementId}/reopen", authenticated(http.HandlerFunc(requirementHandler.Reopen)))
	}
}

// registerDeliveryRoutes mounts the P4 delivery API (issues and reports,
// including the verified report HTML download) behind the bearer middleware.
func registerDeliveryRoutes(mux *http.ServeMux, authenticated func(http.Handler) http.Handler, h *deliveryapi.Handler) {
	if h == nil {
		return
	}
	mux.Handle("GET /api/versions/{versionId}/issues", authenticated(http.HandlerFunc(h.ListIssues)))
	mux.Handle("GET /api/versions/{versionId}/issues/{issueId}", authenticated(http.HandlerFunc(h.GetIssue)))
	mux.Handle("POST /api/versions/{versionId}/issues/{issueId}/confirm", authenticated(http.HandlerFunc(h.ConfirmIssue)))
	mux.Handle("POST /api/versions/{versionId}/issues/{issueId}/dismiss", authenticated(http.HandlerFunc(h.DismissIssue)))
	mux.Handle("POST /api/versions/{versionId}/issues/{issueId}/reopen", authenticated(http.HandlerFunc(h.ReopenIssue)))
	mux.Handle("POST /api/versions/{versionId}/issues/{issueId}/merge", authenticated(http.HandlerFunc(h.MergeIssue)))
	// W2-5 issue retest (API-25); creates a PurposeRetest wave and links it back.
	mux.Handle("POST /api/versions/{versionId}/issues/{issueId}/retest", authenticated(http.HandlerFunc(h.RetestIssue)))
	// W2-4 manual issue creation/update (API-24); the handler is version-scoped
	// and validates the version through the delivery repository.
	mux.Handle("POST /api/versions/{versionId}/issues", authenticated(http.HandlerFunc(h.CreateIssue)))
	mux.Handle("PATCH /api/versions/{versionId}/issues/{issueId}", authenticated(http.HandlerFunc(h.UpdateIssue)))

	mux.Handle("GET /api/versions/{versionId}/reports", authenticated(http.HandlerFunc(h.ListReports)))
	mux.Handle("GET /api/versions/{versionId}/reports/{reportId}", authenticated(http.HandlerFunc(h.GetReport)))
	mux.Handle("GET /api/versions/{versionId}/reports/{reportId}/revisions/{revision}", authenticated(http.HandlerFunc(h.GetReportRevision)))
	mux.Handle("GET /api/versions/{versionId}/reports/{reportId}/revisions/{revision}/html", authenticated(http.HandlerFunc(h.DownloadReportHTML)))
	mux.Handle("GET /api/versions/{versionId}/reports/{reportId}/revisions/{revision}/pdf", authenticated(http.HandlerFunc(h.DownloadReportPDF)))
	mux.Handle("POST /api/versions/{versionId}/reports/{reportId}/regenerate", authenticated(http.HandlerFunc(h.RegenerateReport)))
	// v0.22 W2-7 report artifact export (html/pdf/markdown, storage-backed).
	mux.Handle("POST /api/versions/{versionId}/reports/{reportId}/artifacts", authenticated(http.HandlerFunc(h.CreateReportArtifact)))
}

// registerChainRoutes mounts the P4 read-only exploration-chain endpoint behind
// the bearer middleware.
func registerChainRoutes(mux *http.ServeMux, authenticated func(http.Handler) http.Handler, h *chainapi.Handler) {
	if h == nil {
		return
	}
	mux.Handle("GET /api/versions/{versionId}/exploration-chain", authenticated(http.HandlerFunc(h.Read)))
}

// registerCodeIntelRoutes mounts the P5 code-intelligence surfaces (spec §4.2
// ops #1-#25). Each handler is self-contained and all routes stay behind the
// bearer middleware; a nil group leaves a P0-P4 deployment unchanged.
func registerCodeIntelRoutes(mux *http.ServeMux, authenticated func(http.Handler) http.Handler, h *CodeIntelHandlers) {
	if h == nil {
		return
	}
	if h.Index != nil {
		h.Index.Register(mux, authenticated)
	}
	if h.Anchors != nil {
		h.Anchors.Register(mux, authenticated)
	}
	if h.Reviews != nil {
		h.Reviews.Register(mux, authenticated)
	}
	if h.Impact != nil {
		h.Impact.Register(mux, authenticated)
	}
	if h.Proposals != nil {
		h.Proposals.Register(mux, authenticated)
	}
}
