package openapi

import (
	"encoding/json"
	"io"
	"net/http"
)

// Mount exposes the RPC endpoint, public action catalog and the exact
// generated documents shipped with the service. Call after registration.
func (s *Server) Mount(mux *http.ServeMux, serviceSpec, identitySpec string) {
	mux.Handle("/{$}", s)
	type actionInfo struct{ Name, Version, Auth, Doc, Scope string }
	var catalog []actionInfo
	for _, a := range s.Actions() {
		// Internal service actions and service-specific root operations
		// stay on the legacy RPC endpoint and out of the public catalog.
		if a.Auth == AuthUser {
			catalog = append(catalog, actionInfo{a.Name, a.Version, a.Auth.String(), a.Doc, ScopeOfAction(a.Name)})
		} else if a.Auth != AuthRoot || a.Version == s.Version {
			continue
		}
		mux.HandleFunc("POST /"+a.Name, func(w http.ResponseWriter, r *http.Request) {
			s.serveAction(w, r, a.Name)
		})
	}
	mux.HandleFunc("/api/actions", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"Service": s.Service, "Version": s.Version, "Actions": catalog, "OpenAPI": "/api/openapi.json", "IdentityOpenAPI": "/api/identity.openapi.json"})
	})
	for path, spec := range map[string]string{"/api/openapi.json": serviceSpec, "/api/identity.openapi.json": identitySpec} {
		mux.HandleFunc("GET "+path, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			_, _ = io.WriteString(w, spec)
		})
	}
}
