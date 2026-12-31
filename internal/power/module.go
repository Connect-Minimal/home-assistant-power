// Package power implements Minimal Home Assistant Power for Prusa Connect Local.
package power

import (
	"context"
	_ "embed"
	"errors"
	"io"
	"time"

	"github.com/prusa3d/prusa-connect/sdk/accessapi"
	"github.com/prusa3d/prusa-connect/sdk/busapi"
	"github.com/prusa3d/prusa-connect/sdk/deviceapi"
	"github.com/prusa3d/prusa-connect/sdk/routesapi"
	"github.com/prusa3d/prusa-connect/sdk/wire"
	"github.com/prusa3d/prusa-connect/sdk/wirerpc"
)

const (
	moduleVersion = "0.1.0"
	moduleName    = "minimal-home-assistant-power"
)

//go:embed openapi.json
var spec []byte

type options struct {
	URL   string `json:"ha_url"`
	Token string `json:"ha_token"`
}

// Serve connects the extension to the host over the PCL module protocol.
func Serve(channel io.ReadWriter) error {
	line, err := (wire.Handshake{Protocol: wire.ProtocolMajor, MinMinor: wire.MinMinor, MaxMinor: wire.MaxMinor, Address: wire.StdioAddress}).Line()
	if err != nil {
		return err
	}
	if _, err = io.WriteString(channel, line); err != nil {
		return err
	}
	methods := wirerpc.Methods{}
	conn, err := wirerpc.NewConn(channel, wirerpc.Options{Role: wirerpc.RoleChild, Methods: methods})
	if err != nil {
		return err
	}
	bus := busapi.NewClient(conn)
	app := &service{
		devices: deviceapi.NewClient(conn),
		access:  accessapi.NewClient(conn),
		notify: func(ctx context.Context, endpoint string) {
			ctx, cancel := context.WithTimeout(ctx, time.Second)
			defer cancel()
			_ = bus.Emit(ctx, endpoint, "", struct{}{})
		},
	}
	methods[wirerpc.MethodInfo] = func(context.Context, wirerpc.Call) (any, error) {
		return routesapi.Describe(wirerpc.Info{Name: moduleName, Version: moduleVersion, Contract: wirerpc.Contract, Serves: []wirerpc.Method{wirerpc.MethodConfigure}}, spec)
	}
	methods[wirerpc.MethodConfigure] = wirerpc.ConfigureGranted(func(_ context.Context, settings options, grants wirerpc.Grants) error {
		if grants.Data == "" {
			return errors.New("a data directory is required")
		}
		ha := newAssistant(settings)
		store, err := openMappings(grants.Data, ha.base)
		if err != nil {
			return err
		}
		app.ha, app.store = ha, store
		return nil
	})
	methods[wirerpc.MethodShutdown] = func(context.Context, wirerpc.Call) (any, error) { return nil, nil }
	methods[routesapi.MethodServe] = routesapi.Serve(app.routes())
	return conn.Serve(context.Background())
}
