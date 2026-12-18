package httpapi

import (
	"context"
	"crypto/subtle"
	"errors"
	"net/http"

	"github.com/rabbitears-media/bridge/bridge/api"
	"github.com/rabbitears-media/bridge/bridge/internal/db"
	"github.com/rabbitears-media/bridge/bridge/internal/manager"
	"github.com/rabbitears-media/bridge/bridge/internal/store"
)

type accountKey struct{}

// requireProxy admits only the Rabbit Ears server, which sends the proxy
// secret it was given at registration, and hands the admin's account id on.
func (s *server) requireProxy(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reg, err := s.Store.Registration()
		switch {
		case errors.Is(err, db.ErrNotFound):
			writeError(w, http.StatusUnauthorized, api.ErrorCodeUnauthorized, "not registered")
			return
		case err != nil:
			s.Log.Error("api auth", "error", err)
			writeError(w, http.StatusInternalServerError, api.ErrorCodeInternal, "internal error")
			return
		}
		got := r.Header.Get("X-Rabbit-Ears-Extension-Secret")
		if subtle.ConstantTimeCompare([]byte(got), []byte(reg.ProxySecret)) != 1 {
			writeError(w, http.StatusUnauthorized, api.ErrorCodeUnauthorized, "unauthorized")
			return
		}
		ctx := context.WithValue(r.Context(), accountKey{}, r.Header.Get("X-Rabbit-Ears-Account-Id"))
		r.Body = http.MaxBytesReader(w, r.Body, maxBody)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (s *server) apiMux() http.Handler {
	mux := http.NewServeMux()
	strict := api.NewStrictHandlerWithOptions(admin{s}, nil, api.StrictHTTPServerOptions{
		RequestErrorHandlerFunc: func(w http.ResponseWriter, _ *http.Request, err error) {
			writeError(w, http.StatusBadRequest, api.ErrorCodeBadRequest, err.Error())
		},
		ResponseErrorHandlerFunc: func(w http.ResponseWriter, _ *http.Request, err error) {
			s.Log.Error("api response", "error", err)
			writeError(w, http.StatusInternalServerError, api.ErrorCodeInternal, "internal error")
		},
	})
	api.HandlerWithOptions(strict, api.StdHTTPServerOptions{
		BaseURL:    "/api",
		BaseRouter: mux,
		ErrorHandlerFunc: func(w http.ResponseWriter, _ *http.Request, err error) {
			writeError(w, http.StatusBadRequest, api.ErrorCodeBadRequest, err.Error())
		},
	})
	mux.HandleFunc("/api/", func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, http.StatusNotFound, api.ErrorCodeNotFound, "no such endpoint")
	})
	return mux
}

// admin implements the generated strict server.
type admin struct{ s *server }

func (a admin) internal(err error) api.InternalJSONResponse {
	a.s.Log.Error("api", "error", err)
	return api.InternalJSONResponse{Code: api.ErrorCodeInternal, Message: "internal error"}
}

func badRequest(msg string) api.BadRequestJSONResponse {
	return api.BadRequestJSONResponse{Code: api.ErrorCodeBadRequest, Message: msg}
}

var notFound = api.NotFoundJSONResponse{Code: api.ErrorCodeNotFound, Message: "no such manager"}

func (a admin) GetStatus(context.Context, api.GetStatusRequestObject) (api.GetStatusResponseObject, error) {
	st := api.Status{Version: a.s.Version}
	reg, err := a.s.Store.Registration()
	switch {
	case err == nil:
		st.Registered, st.ServerUrl = true, &reg.ServerURL
	case !errors.Is(err, db.ErrNotFound):
		return api.GetStatus500JSONResponse{InternalJSONResponse: a.internal(err)}, nil
	}
	rs := a.s.state()
	st.LastSyncAt, st.NeedsUpdate, st.RequestsOff = rs.LastSyncAt, rs.NeedsUpdate, rs.RequestsOff
	if rs.LastError != "" {
		st.LastError = &rs.LastError
	}
	return api.GetStatus200JSONResponse(st), nil
}

func (a admin) ListManagers(context.Context, api.ListManagersRequestObject) (api.ListManagersResponseObject, error) {
	ms, err := a.s.Store.Managers()
	if err != nil {
		return api.ListManagers500JSONResponse{InternalJSONResponse: a.internal(err)}, nil
	}
	out := make(api.ListManagers200JSONResponse, 0, len(ms))
	for _, m := range ms {
		out = append(out, toAPIManager(m))
	}
	return out, nil
}

func (a admin) GetManager(_ context.Context, req api.GetManagerRequestObject) (api.GetManagerResponseObject, error) {
	if !req.Kind.Valid() {
		return api.GetManager404JSONResponse{NotFoundJSONResponse: notFound}, nil
	}
	m, err := a.s.Store.Manager(string(req.Kind))
	switch {
	case errors.Is(err, db.ErrNotFound):
		return api.GetManager404JSONResponse{NotFoundJSONResponse: notFound}, nil
	case err != nil:
		return api.GetManager500JSONResponse{InternalJSONResponse: a.internal(err)}, nil
	}
	return api.GetManager200JSONResponse(toAPIManager(m)), nil
}

func (a admin) PutManager(ctx context.Context, req api.PutManagerRequestObject) (api.PutManagerResponseObject, error) {
	in := req.Body
	switch {
	case !req.Kind.Valid():
		return api.PutManager400JSONResponse{BadRequestJSONResponse: badRequest("kind must be radarr or sonarr")}, nil
	case in == nil:
		return api.PutManager400JSONResponse{BadRequestJSONResponse: badRequest("a JSON body is required")}, nil
	case !validHTTPURL(in.Url):
		return api.PutManager400JSONResponse{BadRequestJSONResponse: badRequest("url must be an http or https URL")}, nil
	case in.QualityProfileId <= 0 || in.RootFolder == "":
		return api.PutManager400JSONResponse{BadRequestJSONResponse: badRequest("qualityProfileId and rootFolder are required")}, nil
	}
	key, err := a.apiKey(string(req.Kind), in.ApiKey, in.Url)
	switch {
	case keyMessage(err) != "":
		return api.PutManager400JSONResponse{BadRequestJSONResponse: badRequest(keyMessage(err))}, nil
	case err != nil:
		return api.PutManager500JSONResponse{InternalJSONResponse: a.internal(err)}, nil
	}
	m := &store.Manager{
		Kind: string(req.Kind), URL: in.Url, APIKey: key,
		QualityProfileID: in.QualityProfileId, RootFolder: in.RootFolder,
	}
	created, err := a.s.Store.PutManager(m, accountID(ctx))
	if err != nil {
		return api.PutManager500JSONResponse{InternalJSONResponse: a.internal(err)}, nil
	}
	a.s.poke()
	if created {
		return api.PutManager201JSONResponse(toAPIManager(m)), nil
	}
	return api.PutManager200JSONResponse(toAPIManager(m)), nil
}

func (a admin) DeleteManager(_ context.Context, req api.DeleteManagerRequestObject) (api.DeleteManagerResponseObject, error) {
	if !req.Kind.Valid() {
		return api.DeleteManager404JSONResponse{NotFoundJSONResponse: notFound}, nil
	}
	err := a.s.Store.DeleteManager(string(req.Kind))
	switch {
	case errors.Is(err, db.ErrNotFound):
		return api.DeleteManager404JSONResponse{NotFoundJSONResponse: notFound}, nil
	case err != nil:
		return api.DeleteManager500JSONResponse{InternalJSONResponse: a.internal(err)}, nil
	}
	return api.DeleteManager204Response{}, nil
}

func (a admin) ProbeManager(ctx context.Context, req api.ProbeManagerRequestObject) (api.ProbeManagerResponseObject, error) {
	in := req.Body
	switch {
	case !req.Kind.Valid():
		return api.ProbeManager400JSONResponse{BadRequestJSONResponse: badRequest("kind must be radarr or sonarr")}, nil
	case in == nil:
		return api.ProbeManager400JSONResponse{BadRequestJSONResponse: badRequest("a JSON body is required")}, nil
	case !validHTTPURL(in.Url):
		return api.ProbeManager400JSONResponse{BadRequestJSONResponse: badRequest("url must be an http or https URL")}, nil
	}
	key, err := a.apiKey(string(req.Kind), in.ApiKey, in.Url)
	switch {
	case keyMessage(err) != "":
		return api.ProbeManager400JSONResponse{BadRequestJSONResponse: badRequest(keyMessage(err))}, nil
	case err != nil:
		return api.ProbeManager500JSONResponse{InternalJSONResponse: a.internal(err)}, nil
	}
	mgr, err := a.s.NewManager(string(req.Kind), manager.Config{URL: in.Url, APIKey: key}, a.s.HTTP)
	if err != nil {
		return api.ProbeManager500JSONResponse{InternalJSONResponse: a.internal(err)}, nil
	}
	p, err := mgr.Probe(ctx)
	if err != nil {
		if errors.Is(err, manager.ErrKeyRefused) {
			return api.ProbeManager502JSONResponse{Code: api.ErrorCodeManagerRefused, Message: managerNames[req.Kind] + " refused the API key"}, nil
		}
		return api.ProbeManager502JSONResponse{Code: api.ErrorCodeManagerUnreachable, Message: err.Error()}, nil
	}
	out := api.ProbeManager200JSONResponse{
		Version:         p.Version,
		QualityProfiles: make([]api.QualityProfile, 0, len(p.QualityProfiles)),
		RootFolders:     make([]api.RootFolder, 0, len(p.RootFolders)),
	}
	for _, q := range p.QualityProfiles {
		out.QualityProfiles = append(out.QualityProfiles, api.QualityProfile{Id: q.ID, Name: q.Name})
	}
	for _, f := range p.RootFolders {
		out.RootFolders = append(out.RootFolders, api.RootFolder{Path: f.Path, FreeSpace: f.FreeSpace})
	}
	return out, nil
}

var managerNames = map[api.ManagerKind]string{api.Radarr: "Radarr", api.Sonarr: "Sonarr"}

var (
	errNoKey      = errors.New("no key is stored")
	errNewAddress = errors.New("the key is stored for another address")
)

// keyMessage is the 400 message for a missing key, or "" for any other error.
func keyMessage(err error) string {
	switch {
	case errors.Is(err, errNoKey):
		return "apiKey is required: none is stored"
	case errors.Is(err, errNewAddress):
		return "Enter the API key for a new address"
	}
	return ""
}

// apiKey is the key from the request, or the stored one when it is omitted and
// url is the stored address.
func (a admin) apiKey(kind string, given *string, url string) (string, error) {
	if given != nil && *given != "" {
		return *given, nil
	}
	m, err := a.s.Store.Manager(kind)
	switch {
	case errors.Is(err, db.ErrNotFound):
		return "", errNoKey
	case err != nil:
		return "", err
	}
	key, ok := m.KeyFor(url)
	if !ok {
		return "", errNewAddress
	}
	return key, nil
}

func accountID(ctx context.Context) string {
	id, _ := ctx.Value(accountKey{}).(string)
	return id
}

func toAPIManager(m *store.Manager) api.Manager {
	out := api.Manager{
		Kind: api.ManagerKind(m.Kind), Url: m.URL, QualityProfileId: m.QualityProfileID,
		RootFolder: m.RootFolder, CreatedAt: m.CreatedAt, ModifiedAt: m.ModifiedAt,
	}
	if m.CreatedBy != "" {
		out.CreatedBy = &m.CreatedBy
	}
	if m.ModifiedBy != "" {
		out.ModifiedBy = &m.ModifiedBy
	}
	return out
}
