package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/BigGoChat/biggo-chat-agentcrew/internal/i18n"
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

const bashCompletion = `# {{say:about}}
#   eval "$({{name}} completion bash)"
_agcrew_complete() {
	local cur=${COMP_WORDS[COMP_CWORD]} extra=
	COMPREPLY=()
	if ((COMP_CWORD == 1)); then
		COMPREPLY=($(compgen -W "login claude codex grok opencode agy ls list attach start stop rm master status update version completion help" -- "$cur"))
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
	# The sessions that are running, by name; where one that has ended
	# will do, those too.
	stop | rm) ((COMP_CWORD == 2)) && extra=$("${COMP_WORDS[0]}" ls -q 2>/dev/null) ;;
	attach | start) ((COMP_CWORD == 2)) && extra=$("${COMP_WORDS[0]}" ls -a -q 2>/dev/null) ;;
	ls | list) extra="-a" ;;
	master) ((COMP_CWORD == 2)) && extra="status enable disable" ;;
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

const zshCompletion = `# {{say:about}}
#   eval "$({{name}} completion zsh)"
_agcrew_complete() {
	local -a commands extra
	commands=(
		'login:{{say:login}}'
		'claude:{{say:launch.claude}}'
		'codex:{{say:launch.codex}}'
		'grok:{{say:launch.grok}}'
		'opencode:{{say:launch.opencode}}'
		'agy:{{say:launch.agy}}'
		'ls:{{say:ls}}'
		'list:{{say:ls}}'
		'attach:{{say:attach}}'
		'start:{{say:start}}'
		'master:{{say:master}}'
		'stop:{{say:stop}}'
		'rm:{{say:stop}}'
		'status:{{say:status}}'
		'update:{{say:update}}'
		'version:{{say:version}}'
		'completion:{{say:completion}}'
	)
	if ((CURRENT == 2)); then
		_describe -t commands '{{say:commands}}' commands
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
	stop | rm)
		# The sessions that are running, by name.
		((CURRENT == 3)) && compadd -- ${(f)"$($words[1] ls -q 2>/dev/null)"}
		return
		;;
	attach | start)
		# Those, and the ones that have ended and can be started.
		((CURRENT == 3)) && compadd -- ${(f)"$($words[1] ls -a -q 2>/dev/null)"}
		return
		;;
	ls | list)
		((CURRENT == 3)) && compadd -- -a
		return
		;;
	master)
		((CURRENT == 3)) && compadd status enable disable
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

const fishCompletion = `# {{say:about}}
#   {{name}} completion fish | source
complete -c {{name}} -f
complete -c {{name}} -n __fish_use_subcommand -a login -d '{{say:login}}'
complete -c {{name}} -n __fish_use_subcommand -a claude -d '{{say:launch.claude}}'
complete -c {{name}} -n __fish_use_subcommand -a codex -d '{{say:launch.codex}}'
complete -c {{name}} -n __fish_use_subcommand -a grok -d '{{say:launch.grok}}'
complete -c {{name}} -n __fish_use_subcommand -a opencode -d '{{say:launch.opencode}}'
complete -c {{name}} -n __fish_use_subcommand -a agy -d '{{say:launch.agy}}'
complete -c {{name}} -n __fish_use_subcommand -a ls -d '{{say:ls}}'
complete -c {{name}} -n __fish_use_subcommand -a list -d '{{say:ls}}'
complete -c {{name}} -n __fish_use_subcommand -a attach -d '{{say:attach}}'
complete -c {{name}} -n __fish_use_subcommand -a start -d '{{say:start}}'
complete -c {{name}} -n __fish_use_subcommand -a stop -d '{{say:stop}}'
complete -c {{name}} -n __fish_use_subcommand -a rm -d '{{say:stop}}'
complete -c {{name}} -n '__fish_seen_subcommand_from stop rm' -a '({{name}} ls -q 2>/dev/null)'
complete -c {{name}} -n '__fish_seen_subcommand_from attach start' -a '({{name}} ls -a -q 2>/dev/null)'
complete -c {{name}} -n '__fish_seen_subcommand_from ls list' -a '-a'
complete -c {{name}} -n __fish_use_subcommand -a master -d '{{say:master}}'
complete -c {{name}} -n '__fish_seen_subcommand_from master' -a 'status enable disable'
complete -c {{name}} -n __fish_use_subcommand -a status -d '{{say:status}}'
complete -c {{name}} -n __fish_use_subcommand -a update -d '{{say:update}}'
complete -c {{name}} -n __fish_use_subcommand -a version -d '{{say:version}}'
complete -c {{name}} -n __fish_use_subcommand -a completion -d '{{say:completion}}'
complete -c {{name}} -n '__fish_seen_subcommand_from login' -l server -x -d '{{say:server}}'
complete -c {{name}} -n '__fish_seen_subcommand_from completion' -a 'bash zsh fish'
complete -c {{name}} -n '__fish_seen_subcommand_from claude codex grok opencode agy' -a '(__fish_complete_subcommand)'
complete -c {{name}} -n '__fish_seen_subcommand_from claude codex grok opencode agy' -l continue -d '{{say:continue}}'
complete -c {{name}} -n '__fish_seen_subcommand_from claude grok agy' -l resume -x -d '{{say:resume}}'
complete -c {{name}} -n '__fish_seen_subcommand_from codex' -a resume -d '{{say:resume}}'
complete -c {{name}} -n '__fish_seen_subcommand_from opencode' -l session -x -d '{{say:resume}}'
complete -c {{name}} -n '__fish_seen_subcommand_from opencode' -l model -x -d '{{say:model}}'
complete -c {{name}} -n '__fish_seen_subcommand_from agy' -l conversation -x -d '{{say:conversation}}'
`

var completionScripts = map[string]string{"bash": bashCompletion, "zsh": zshCompletion, "fish": fishCompletion}

// rcFiles is where each shell reads its settings from.
var rcFiles = map[string]string{"bash": "~/.bashrc", "zsh": "~/.zshrc", "fish": "~/.config/fish/config.fish"}

// completionWords is what the scripts say to a person, by the name of the
// placeholder each goes into ({{say:login}}), in the person's language.
func completionWords(shell, name string) map[string]string {
	launch := func(product string) string { return i18n.Tf("Start %s and bring this session online", product) }
	return map[string]string{
		"about":           i18n.Tf("%s completion for %s. Add this to %s:", name, shell, rcFiles[shell]),
		"commands":        i18n.T("commands"),
		"login":           i18n.T("Save the agentcrew token"),
		"launch.claude":   launch("Claude Code"),
		"launch.codex":    launch("Codex"),
		"launch.grok":     launch("Grok Build"),
		"launch.opencode": launch("opencode"),
		"launch.agy":      launch("Antigravity CLI"),
		"ls":              i18n.T("List the sessions that are running"),
		"attach":          i18n.T("Show a session on this terminal"),
		"start":           i18n.T("Bring a session that has ended back online"),
		"stop":            i18n.T("End a running session"),
		"master":          i18n.T("Run the AgentMaster, which brings ended sessions back"),
		"status":          i18n.T("Show the current settings"),
		"update":          i18n.T("Upgrade to the latest version"),
		"version":         i18n.T("Show the version"),
		"completion":      i18n.T("Print the Tab completion setup for a shell"),
		"server":          i18n.T("URL of the server"),
		"continue":        i18n.T("Continue the last session in this directory"),
		"resume":          i18n.T("Continue the given session"),
		"model":           i18n.T("Choose the model"),
		"conversation":    i18n.T("Continue the given conversation"),
	}
}

// shellWord makes a translation safe where the scripts put it: after a #
// or between single quotes, in what the shell evaluates.
var shellWord = strings.NewReplacer("'", "’", `\`, "", "\n", " ", "\r", " ")

var commandName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// completionFor is the completion script of a shell for the command name:
// the name the executable is run under, so that a link to it or a copy
// with a shorter name is completed as well.
func completionFor(shell, name string) (string, error) {
	script, ok := completionScripts[shell]
	if !ok {
		return "", i18n.Errorf("no completion for %s; bash, zsh and fish are supported", shell)
	}
	// The name goes into a script that the shell evaluates.
	if !commandName.MatchString(name) {
		name = "agcrew"
	}
	for key, word := range completionWords(shell, name) {
		script = strings.ReplaceAll(script, "{{say:"+key+"}}", shellWord.Replace(word))
	}
	return strings.ReplaceAll(script, "{{name}}", name), nil
}

func cmdCompletion(args []string) error {
	if len(args) != 1 {
		return errors.New(i18n.T("usage: agcrew completion bash|zsh|fish"))
	}
	script, err := completionFor(args[0], filepath.Base(os.Args[0]))
	if err != nil {
		return err
	}
	fmt.Print(script)
	return nil
}
