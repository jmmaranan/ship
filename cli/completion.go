package cli

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/jmmaranan/ship"
)

func runCompletion(args []string, stdout, stderr io.Writer) int {
	if len(args) != 1 {
		return usageError(stderr, "usage: ship completion <bash|zsh|fish>")
	}
	switch args[0] {
	case "bash":
		_, _ = io.WriteString(stdout, bashCompletionScript)
		return 0
	case "zsh":
		_, _ = io.WriteString(stdout, zshCompletionScript)
		return 0
	case "fish":
		_, _ = io.WriteString(stdout, fishCompletionScript)
		return 0
	default:
		return usageError(stderr, fmt.Sprintf("unsupported shell %q (want bash, zsh, or fish)", args[0]))
	}
}

func runDynamicComplete(ctx context.Context, args []string, opts *GlobalOptions, stdout io.Writer) int {
	kind := "subcommand"
	prefix := ""
	if len(args) >= 1 {
		kind = args[0]
	}
	if len(args) >= 2 {
		prefix = args[1]
	}
	var cands []string
	switch kind {
	case "subcommand":
		for _, s := range subcommands {
			if s != cmdComplete {
				cands = append(cands, s)
			}
		}
	case "do":
		for _, spec := range commandCatalog {
			cands = append(cands, spec.Action)
		}
	case cmdFocus, "ws", "space", keyTerm:
		cands = append(cands, dynamicSessionCandidates(ctx, kind, opts)...)
	}
	for _, c := range cands {
		if strings.HasPrefix(c, prefix) {
			_, _ = fmt.Fprintln(stdout, c)
		}
	}
	return 0
}

func dynamicSessionCandidates(ctx context.Context, kind string, opts *GlobalOptions) []string {
	var out []string
	if kind == cmdFocus {
		out = append(out, "alert")
	}
	res, err := runLS(ctx, opts)
	if err != nil {
		return out
	}
	m, ok := res.(map[string]any)
	if !ok {
		return out
	}
	includeTerms := kind != "ws" && kind != "space"
	spaces := asMapSlice(m["spaces"])
	for _, sp := range spaces {
		out = appendSpaceCandidates(out, sp, kind == cmdFocus, includeTerms)
	}
	return out
}

func appendSpaceCandidates(out []string, sp map[string]any, prefixSpace, includeTerms bool) []string {
	if name, okN := sp[keyName].(string); okN && name != "" {
		if prefixSpace {
			out = append(out, "ws:"+name)
		} else {
			out = append(out, name)
		}
	}
	if !includeTerms {
		return out
	}
	for _, tb := range asMapSlice(sp["tabs"]) {
		for _, pn := range asMapSlice(tb["panes"]) {
			if addr, okA := pn[keyTerm].(string); okA && addr != "" {
				out = append(out, addr)
			}
		}
	}
	return out
}

func asMapSlice(v any) []map[string]any {
	switch s := v.(type) {
	case []map[string]any:
		return s
	case []any:
		out := make([]map[string]any, 0, len(s))
		for _, item := range s {
			if m, ok := item.(map[string]any); ok {
				out = append(out, m)
			}
		}
		return out
	default:
		return nil
	}
}

const bashCompletionScript = `_ship_completions() {
  local cur prev full kind="subcommand" have_bc=0
  local colon_prefix=""
  if declare -F _get_comp_words_by_ref >/dev/null 2>&1; then
    _get_comp_words_by_ref -n : cur prev
    full="$cur"
    have_bc=1
  else
    cur="${COMP_WORDS[COMP_CWORD]}"
    prev="${COMP_WORDS[COMP_CWORD-1]}"
    full="$cur"
    if [[ "$COMP_WORDBREAKS" == *:* ]]; then
      if [[ "$cur" == ":" && "$COMP_CWORD" -ge 2 ]]; then
        colon_prefix="${COMP_WORDS[COMP_CWORD-1]}:"
        full="$colon_prefix"
        prev="${COMP_WORDS[COMP_CWORD-2]}"
      elif [[ "$prev" == ":" && "$COMP_CWORD" -ge 3 ]]; then
        colon_prefix="${COMP_WORDS[COMP_CWORD-2]}:"
        full="${colon_prefix}${cur}"
        prev="${COMP_WORDS[COMP_CWORD-3]}"
      elif [[ "$cur" == *:* ]]; then
        colon_prefix="${cur%:*}:"
      fi
    fi
  fi
  case "$prev" in
    do) kind="do" ;;
    focus) kind="focus" ;;
    select|rename|pin|close|--space) kind="ws" ;;
  esac
  COMPREPLY=()
  local line
  while IFS= read -r line; do
    [[ -n "$line" && "$line" == "$full"* ]] || continue
    local cand="$line"
    if [[ -n "$colon_prefix" ]]; then
      cand="${line#"$colon_prefix"}"
    fi
    local escaped
    printf -v escaped '%q' "$cand"
    COMPREPLY+=("$escaped")
  done < <(ship __complete "$kind" "$full" 2>/dev/null)
  if declare -F __ltrim_colon_completions >/dev/null 2>&1; then
    __ltrim_colon_completions "$full"
  fi
}
complete -F _ship_completions ship
`

const zshCompletionScript = `#compdef ship
_ship() {
  local kind="subcommand"
  case "${words[CURRENT-1]}" in
    do) kind="do" ;;
    focus) kind="focus" ;;
    select|rename|pin|close|--space) kind="ws" ;;
  esac
  local -a cands
  cands=("${(@f)$(ship __complete "$kind" "${words[CURRENT]}" 2>/dev/null)}")
  cands=(${cands:#})
  (( ${#cands} )) && compadd -- "${cands[@]}"
}
compdef _ship ship
`

const fishCompletionScript = `complete -c ship -f -a '(ship __complete subcommand (commandline -ct) 2>/dev/null)' -n '__fish_use_subcommand'
complete -c ship -f -a '(ship __complete do (commandline -ct) 2>/dev/null)' -n '__fish_seen_subcommand_from do'
complete -c ship -f -a '(ship __complete focus (commandline -ct) 2>/dev/null)' -n '__fish_seen_subcommand_from focus'
complete -c ship -f -a '(ship __complete ws (commandline -ct) 2>/dev/null)' -n '__fish_seen_subcommand_from ws workspace'
`

var _ = (*ship.Error)(nil)
