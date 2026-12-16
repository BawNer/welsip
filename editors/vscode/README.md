# welsip VS Code / Cursor Extension

Provides syntax highlighting (embedded Go in `<domain>`/`<usecase>`/`<test>`, SQL in `<sql>`, and `.wsp` DSL), snippets, and works alongside `welsip-ls` (Language Server).

## Installing Locally

Copy or symlink `editors/vscode` into your editor's extensions directory:

```bash
ln -s "$(pwd)/editors/vscode" ~/.vscode/extensions/welsip-vscode
```

## Installing the Language Server (`welsip-ls`)

```bash
go install github.com/BawNer/welsip/cmd/welsip-ls@latest
```

`welsip-ls` communicates over stdio JSON-RPC 2.0 and provides live `.wsp` parsing diagnostics, Clean Architecture layer-boundary squiggles, `@decorator` / tag completions, and hover documentation.
