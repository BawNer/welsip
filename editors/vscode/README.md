# gwan VS Code / Cursor Extension

Provides syntax highlighting (embedded Go in `<domain>`/`<usecase>`/`<test>`, SQL in `<sql>`, and `.gwan` DSL), snippets, and works alongside `gwan-ls` (Language Server).

## Installing Locally

Copy or symlink `editors/vscode` into your editor's extensions directory:

```bash
ln -s "$(pwd)/editors/vscode" ~/.vscode/extensions/gwan-vscode
```

## Installing the Language Server (`gwan-ls`)

```bash
go install github.com/BawNer/gwan/cmd/gwan-ls@latest
```

`gwan-ls` communicates over stdio JSON-RPC 2.0 and provides live `.gwan` parsing diagnostics, Clean Architecture layer-boundary squiggles, `@decorator` / tag completions, and hover documentation.
