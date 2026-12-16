package main

import (
	"fmt"
	"strings"
)

func runCompletion(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: welsip completion <zsh|bash|fish>")
	}
	shell := strings.ToLower(strings.TrimSpace(args[0]))
	switch shell {
	case "zsh":
		fmt.Print(zshCompletion)
	case "bash":
		fmt.Print(bashCompletion)
	case "fish":
		fmt.Print(fishCompletion)
	default:
		return fmt.Errorf("unsupported shell %q (expected zsh, bash, or fish)", shell)
	}
	return nil
}

const zshCompletion = `#compdef welsip

_welsip() {
  local -a commands
  commands=(
    'init:Scaffold a new welsip project'
    'new:Scaffold feature, component, domain, worker, or sql'
    'build:Compile .wsp SFC files into Clean Architecture Go'
    'test:Compile <test> blocks and run go test'
    'dev:Start incremental compiler, HMR proxy, and DevTools'
    'fmt:Format .wsp SFC files'
    'lint:Check Clean Architecture, routes, and style'
    'doctor:Inspect environment and project health'
    'graph:Display Clean Architecture dependency graph'
    'migrate:Manage SQL migrations'
    'eject:Verify standalone Go sources'
    'completion:Generate shell completion scripts'
    'version:Print welsip version'
  )

  if (( CURRENT == 2 )); then
    _describe 'command' commands
    return
  fi

  case "$words[2]" in
    new)
      _values 'kind' 'feature' 'component' 'domain' 'worker' 'sql'
      ;;
    migrate)
      _values 'action' 'create' 'status'
      ;;
    completion)
      _values 'shell' 'zsh' 'bash' 'fish'
      ;;
  esac
}

compdef _welsip welsip
`

const bashCompletion = `_welsip_completions() {
  local cur prev words
  cur="${COMP_WORDS[COMP_CWORD]}"
  prev="${COMP_WORDS[COMP_CWORD-1]}"

  if [[ ${COMP_CWORD} -eq 1 ]]; then
    COMPREPLY=( $(compgen -W "init new build test dev fmt lint doctor graph migrate eject completion version" -- "${cur}") )
    return 0
  fi

  case "${COMP_WORDS[1]}" in
    new)
      COMPREPLY=( $(compgen -W "feature component domain worker sql" -- "${cur}") )
      ;;
    migrate)
      COMPREPLY=( $(compgen -W "create status" -- "${cur}") )
      ;;
    completion)
      COMPREPLY=( $(compgen -W "zsh bash fish" -- "${cur}") )
      ;;
  esac
}

complete -F _welsip_completions welsip
`

const fishCompletion = `complete -c welsip -f
complete -c welsip -n "__fish_use_subcommand" -a "init new build test dev fmt lint doctor graph migrate eject completion version"
complete -c welsip -n "__fish_seen_subcommand_from new" -a "feature component domain worker sql"
complete -c welsip -n "__fish_seen_subcommand_from migrate" -a "create status"
complete -c welsip -n "__fish_seen_subcommand_from completion" -a "zsh bash fish"
`
