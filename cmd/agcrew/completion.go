package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// The completion scripts. Each completes agcrew's own commands, and
// after a launcher hands the rest of the line to the completion the shell
// has for that CLI, since the rest of the line is the CLI's. The options
// agcrew itself gives a meaning to (continuing a session) are offered
// besides, for a CLI the shell has no completion for.
//
// The three say the same thing in three languages; a command or an option
// added to one goes into all of them (TestCompletionScripts checks the
// commands).

const bashCompletion = `# {{name}} 的 bash 補全。在 ~/.bashrc 加上：
#   eval "$({{name}} completion bash)"
_agcrew_complete() {
	local cur=${COMP_WORDS[COMP_CWORD]} extra=
	COMPREPLY=()
	if ((COMP_CWORD == 1)); then
		COMPREPLY=($(compgen -W "login claude codex grok opencode agy status update version completion help" -- "$cur"))
		return
	fi
	case ${COMP_WORDS[1]} in
	login) extra="--server" ;;
	completion) ((COMP_CWORD == 2)) && extra="bash zsh fish" ;;
	claude) extra="--continue --resume" ;;
	codex) extra="--continue resume" ;;
	grok) extra="--continue --resume" ;;
	opencode) extra="--continue --session --model" ;;
	agy) extra="--continue --conversation --resume" ;;
	esac
	case ${COMP_WORDS[1]} in
	claude | codex | grok | opencode | agy)
		# The name differs between versions of bash-completion.
		if declare -F _comp_command_offset >/dev/null; then
			_comp_command_offset 1
		elif declare -F _command_offset >/dev/null; then
			_command_offset 1
		fi
		;;
	esac
	if ((${#COMPREPLY[@]} == 0)) && [[ -n $extra ]]; then
		COMPREPLY=($(compgen -W "$extra" -- "$cur"))
	fi
}
complete -F _agcrew_complete {{name}}
`

const zshCompletion = `# {{name}} 的 zsh 補全。在 ~/.zshrc 加上：
#   eval "$({{name}} completion zsh)"
_agcrew_complete() {
	local -a commands extra
	commands=(
		'login:儲存 agentcrew token'
		'claude:啟動 Claude Code，並讓這個 session 上線'
		'codex:啟動 Codex，並讓這個 session 上線'
		'grok:啟動 Grok Build，並讓這個 session 上線'
		'opencode:啟動 opencode，並讓這個 session 上線'
		'agy:啟動 Antigravity CLI，並讓這個 session 上線'
		'status:顯示目前的設定'
		'update:升級到最新版本'
		'version:顯示版本'
		'completion:印出 shell 的 Tab 補全設定'
	)
	if ((CURRENT == 2)); then
		_describe -t commands '指令' commands
		return
	fi
	case $words[2] in
	login)
		compadd -- --server
		return
		;;
	completion)
		((CURRENT == 3)) && compadd bash zsh fish
		return
		;;
	claude) extra=(--continue --resume) ;;
	codex) extra=(--continue resume) ;;
	grok) extra=(--continue --resume) ;;
	opencode) extra=(--continue --session --model) ;;
	agy) extra=(--continue --conversation --resume) ;;
	*) return 1 ;;
	esac
	if (($+_comps[$words[2]])); then
		shift words
		((CURRENT--))
		_normal
		return
	fi
	compadd -a extra
	_files
}
if ! (($+functions[compdef])); then
	autoload -Uz compinit && compinit
fi
compdef _agcrew_complete {{name}}
`

const fishCompletion = `# {{name}} 的 fish 補全。在 ~/.config/fish/config.fish 加上：
#   {{name}} completion fish | source
complete -c {{name}} -f
complete -c {{name}} -n __fish_use_subcommand -a login -d '儲存 agentcrew token'
complete -c {{name}} -n __fish_use_subcommand -a claude -d '啟動 Claude Code，並讓這個 session 上線'
complete -c {{name}} -n __fish_use_subcommand -a codex -d '啟動 Codex，並讓這個 session 上線'
complete -c {{name}} -n __fish_use_subcommand -a grok -d '啟動 Grok Build，並讓這個 session 上線'
complete -c {{name}} -n __fish_use_subcommand -a opencode -d '啟動 opencode，並讓這個 session 上線'
complete -c {{name}} -n __fish_use_subcommand -a agy -d '啟動 Antigravity CLI，並讓這個 session 上線'
complete -c {{name}} -n __fish_use_subcommand -a status -d '顯示目前的設定'
complete -c {{name}} -n __fish_use_subcommand -a update -d '升級到最新版本'
complete -c {{name}} -n __fish_use_subcommand -a version -d '顯示版本'
complete -c {{name}} -n __fish_use_subcommand -a completion -d '印出 shell 的 Tab 補全設定'
complete -c {{name}} -n '__fish_seen_subcommand_from login' -l server -x -d '伺服器的網址'
complete -c {{name}} -n '__fish_seen_subcommand_from completion' -a 'bash zsh fish'
complete -c {{name}} -n '__fish_seen_subcommand_from claude codex grok opencode agy' -a '(__fish_complete_subcommand)'
complete -c {{name}} -n '__fish_seen_subcommand_from claude codex grok opencode agy' -l continue -d '接續這個目錄上一次的 session'
complete -c {{name}} -n '__fish_seen_subcommand_from claude grok agy' -l resume -x -d '接續指定的 session'
complete -c {{name}} -n '__fish_seen_subcommand_from codex' -a resume -d '接續指定的 session'
complete -c {{name}} -n '__fish_seen_subcommand_from opencode' -l session -x -d '接續指定的 session'
complete -c {{name}} -n '__fish_seen_subcommand_from opencode' -l model -x -d '指定模型'
complete -c {{name}} -n '__fish_seen_subcommand_from agy' -l conversation -x -d '接續指定的對話'
`

var completionScripts = map[string]string{"bash": bashCompletion, "zsh": zshCompletion, "fish": fishCompletion}

var commandName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// completionFor is the completion script of a shell for the command name:
// the name the executable is run under, so that a link to it or a copy
// with a shorter name is completed as well.
func completionFor(shell, name string) (string, error) {
	script, ok := completionScripts[shell]
	if !ok {
		return "", fmt.Errorf("沒有 %s 的補全，支援的是 bash、zsh、fish", shell)
	}
	// The name goes into a script that the shell evaluates.
	if !commandName.MatchString(name) {
		name = "agcrew"
	}
	return strings.ReplaceAll(script, "{{name}}", name), nil
}

func cmdCompletion(args []string) error {
	if len(args) != 1 {
		return errors.New("用法：agcrew completion bash|zsh|fish")
	}
	script, err := completionFor(args[0], filepath.Base(os.Args[0]))
	if err != nil {
		return err
	}
	fmt.Print(script)
	return nil
}
