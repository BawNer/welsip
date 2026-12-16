# Changelog

All notable changes to **gwan** follow Semantic Versioning starting at `v1.0.0`.

## v1.0.0 — 2026-12-16
- **Production Middleware Stack (`gwanrt`)**: `RequestIDMiddleware`, `RecoveryMiddleware`, `AccessLogMiddleware`, and `Chain` wired automatically in `di.BuildApp`.
- **Custom Go Escape Hatches**: `providers` and `middleware` in `gwan.json` plus `di.WithMiddleware`, `di.WithRoute`, `di.WithShutdownHook`, and `App.Close(ctx)` lifecycle cleanup.
- **SQL Readiness Probe**: `sqlstore.RegisterHealthCheck` for `/_gwan/ready`.
- **Cross-File LSP (`gwan-ls`)**: `textDocument/definition`, `textDocument/references`, and `textDocument/rename` across `.gwan` workspaces.
- **Full E2E Server Test**: End-to-end integration test (`TestEndToEndOrdersServer`) exercising REST, RPC, `@cache`, `/metrics`, probes, `X-Request-ID`, and `SIGTERM` shutdown.
- **Documentation**: `docs/PRODUCTION.md`, `CONTRIBUTING.md`, and SemVer API freeze.

## v0.9.0
- `gwan fmt` (`--check`), `gwan lint` (`--strict`), `gwan doctor`, `gwan new domain|worker|sql`, interactive `gwan init`, `gwan completion zsh|bash|fish`, cross-platform release workflow, and `scripts/install.sh`.

## v0.8.0
- Forward Go compatibility `"edition"` (`"2026"`, `"pure-go"`) and granular `"sugar"` toggles, golden Clean Architecture tests, `gwanrt` API contract tests, and multi-Go CI matrix (`1.24`, `stable`).

## v0.7.0
- Volar-style virtual `.gwan -> .go` projection with bidirectional line maps and optional `gopls` subprocess bridge in `gwan-ls`.

## v0.6.0
- Second transport plugin `rpc` (`<rpc service="..." method="..." />`) generating Protobuf v3 (`api/proto/*.proto`) and HTTP/JSON RPC handlers alongside `httpstd`.

## v0.5.0
- Prometheus `/metrics` plugin, `/_gwan/live` & `/_gwan/ready` probes, SQL `Migrator`, and `gwan migrate create|status`.

## v0.4.0
- Canonical module path `github.com/BawNer/gwan`, implicit `ctx` auto-threading, fused `.filter().map()`, untyped `.map()`, `gwan.Map[Target](src)`, `gwan-ls`, and VS Code extension.

## v0.3.0
- `<test>` blocks, auto-generated `mocks.Mock<Port>`, `gwan test`, `@cache`, `auth` + `@from("auth.*")`, `rateLimit`, `<cron>`, and `<subscribe>`.

## v0.2.0
- Built-in Nuxt-style DevTools inspector at `/_gwan/devtools`, `sqlstore` plugin (`<sql>`), `gwan init`, `gwan new feature`, CI, and MIT license.

## v0.1.0
- Initial `.gwan` SFC parser, Clean Architecture `gwanc` compiler, Go+ sugar (`async`/`await`/`await.all`, `?`, `=>`, `??`, `inject[]`, `@tx`/`@trace`/`@retry`), `httpstd`/`memstore`/`openapi` plugins, and zero-downtime `gwan dev` proxy.
