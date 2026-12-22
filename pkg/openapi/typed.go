package openapi

import (
	"context"
	"reflect"
)

// TypedHandler is an action handler with named request and response types:
// the parameters are bound into *Req, the result is a *Resp.
type TypedHandler[Req any, Resp any] func(ctx context.Context, req *Request, in *Req) (*Resp, error)

// RegisterTyped registers an action whose parameters and result are named
// Go types (the contract). The types are recorded on the action, which is
// what the contract generator reflects over; binding is left to the
// handler, because a few parameters (id lists, paging) are read from the
// raw request with their own syntax rules.
//
// A handler that returns a nil response without an error produces an empty
// object.
func RegisterTyped[Req any, Resp any](srv *Server, version, name string, level AuthLevel, doc string, h TypedHandler[Req, Resp]) {
	if version == "" {
		version = srv.Version
	}
	srv.RegisterVersioned(name, version, level, doc, func(ctx context.Context, req *Request) (any, error) {
		out, err := h(ctx, req, new(Req))
		if err != nil {
			return nil, err
		}
		if out == nil {
			return map[string]any{}, nil
		}
		return out, nil
	})
	srv.mu.Lock()
	defer srv.mu.Unlock()
	if a, ok := srv.actions[name]; ok {
		a.Request = reflect.TypeOf(*new(Req))
		a.Response = reflect.TypeOf(*new(Resp))
		srv.actions[name] = a
	}
}
