package cmd

import (
	"fmt"
	"os"
)

const bashCompletion = `# Shell wrapper: allows cb to change the parent shell's directory (e.g. after worktree create).
cb() {
    command claudebox "$@"
    local ret=$?
    local _cb_chdir="/tmp/cb-chdir-$$"
    if [[ -f "$_cb_chdir" ]]; then
        local _cb_dir
        _cb_dir=$(cat "$_cb_chdir")
        rm -f "$_cb_chdir"
        if [[ -d "$_cb_dir" ]]; then
            cd "$_cb_dir" || true
        fi
    fi
    return $ret
}

_cb() {
    local cur prev words cword
    _init_completion || return

    local top_commands="run shell attach exec list ls destroy rm build init worktree wt completion"
    local wt_commands="create ls list merge rm remove prune"

    case "$cword" in
    1)
        COMPREPLY=($(compgen -W "$top_commands" -- "$cur"))
        return
        ;;
    esac

    case "${words[1]}" in
    run)
        if [[ "$cur" == -* ]]; then
            COMPREPLY=($(compgen -W "--detach -d" -- "$cur"))
        fi
        ;;
    worktree|wt)
        if [[ "$cword" -eq 2 ]]; then
            COMPREPLY=($(compgen -W "$wt_commands" -- "$cur"))
        elif [[ "$cword" -eq 3 ]]; then
            case "${words[2]}" in
            merge|rm|remove)
                local branches
                branches=$(git worktree list --porcelain 2>/dev/null | awk '/^branch/ {sub("refs/heads/",""); print $2}')
                COMPREPLY=($(compgen -W "$branches" -- "$cur"))
                ;;
            esac
        fi
        ;;
    destroy|rm)
        if [[ "$cword" -eq 2 ]]; then
            local containers
            containers=$(cb list 2>/dev/null | awk 'NR>1 {print $1}')
            COMPREPLY=($(compgen -W "$containers" -- "$cur"))
        fi
        ;;
    exec)
        if [[ "$cword" -eq 2 ]]; then
            local containers
            containers=$(cb list 2>/dev/null | awk 'NR>1 {print $1}')
            COMPREPLY=($(compgen -W "$containers" -- "$cur"))
        fi
        ;;
    completion)
        if [[ "$cword" -eq 2 ]]; then
            COMPREPLY=($(compgen -W "bash zsh fish" -- "$cur"))
        fi
        ;;
    esac
}

complete -F _cb cb
complete -F _cb claudebox
`

const zshCompletion = `# Shell wrapper: allows cb to change the parent shell's directory (e.g. after worktree create).
cb() {
    command claudebox "$@"
    local ret=$?
    local _cb_chdir="/tmp/cb-chdir-$$"
    if [[ -f "$_cb_chdir" ]]; then
        local _cb_dir
        _cb_dir=$(cat "$_cb_chdir")
        rm -f "$_cb_chdir"
        if [[ -d "$_cb_dir" ]]; then
            cd "$_cb_dir" || true
        fi
    fi
    return $ret
}

_cb() {
    local state

    _arguments \
        '1: :->command' \
        '*: :->args'

    case $state in
    command)
        _values 'command' \
            'run[Create container and start a Claude session]' \
            'shell[Open interactive bash in the container]' \
            'attach[Resume a Claude session]' \
            'exec[Run a command in a running box non-interactively]' \
            'list[List all claudebox containers]' \
            'ls[List all claudebox containers]' \
            'destroy[Remove a container]' \
            'rm[Remove a container]' \
            'build[Build proxy and agent Docker images]' \
            'init[Initialize project for claudebox]' \
            'worktree[Manage git worktrees]' \
            'wt[Manage git worktrees]' \
            'completion[Print shell completion script]'
        ;;
    args)
        case $words[2] in
        run)
            _values 'flag' \
                '--detach[Ensure box and exit without attaching a session]' \
                '-d[Ensure box and exit without attaching a session]'
            ;;
        worktree|wt)
            if [[ $#words -eq 3 ]]; then
                _values 'subcommand' \
                    'create[Create a new worktree]' \
                    'ls[List worktrees]' \
                    'list[List worktrees]' \
                    'merge[Merge worktree branch]' \
                    'rm[Remove a worktree]' \
                    'remove[Remove a worktree]' \
                    'prune[Remove all merged worktrees]'
            elif [[ $#words -eq 4 ]]; then
                case $words[3] in
                merge|rm|remove)
                    local branches
                    branches=(${(f)"$(git worktree list --porcelain 2>/dev/null | awk '/^branch/ {sub("refs/heads/",""); print $2}')"})
                    _values 'branch' $branches
                    ;;
                esac
            fi
            ;;
        destroy|rm)
            if [[ $#words -eq 3 ]]; then
                local containers
                containers=(${(f)"$(cb list 2>/dev/null | awk 'NR>1 {print $1}')"})
                _values 'container' $containers
            fi
            ;;
        exec)
            if [[ $#words -eq 3 ]]; then
                local containers
                containers=(${(f)"$(cb list 2>/dev/null | awk 'NR>1 {print $1}')"})
                _values 'container' $containers
            fi
            ;;
        completion)
            _values 'shell' bash zsh fish
            ;;
        esac
        ;;
    esac
}

compdef _cb cb
compdef _cb claudebox
`

const fishCompletion = `# Shell wrapper: allows cb to change the parent shell's directory (e.g. after worktree create).
function cb --wraps=claudebox
    command claudebox $argv
    set -l ret $status
    set -l _cb_chdir "/tmp/cb-chdir-$fish_pid"
    if test -f "$_cb_chdir"
        set -l _cb_dir (cat "$_cb_chdir")
        rm -f "$_cb_chdir"
        if test -d "$_cb_dir"
            cd "$_cb_dir"
        end
    end
    return $ret
end

# cb fish completion

set -l cb_commands run shell attach exec list ls destroy rm build init worktree wt completion

complete -c cb -f -n "not __fish_seen_subcommand_from $cb_commands" -a run     -d 'Create container and start a Claude session'
complete -c cb -f -n "not __fish_seen_subcommand_from $cb_commands" -a shell   -d 'Open interactive bash in the container'
complete -c cb -f -n "not __fish_seen_subcommand_from $cb_commands" -a attach  -d 'Resume a Claude session'
complete -c cb -f -n "not __fish_seen_subcommand_from $cb_commands" -a exec    -d 'Run a command in a running box non-interactively'
complete -c cb -f -n "not __fish_seen_subcommand_from $cb_commands" -a list    -d 'List all claudebox containers'
complete -c cb -f -n "not __fish_seen_subcommand_from $cb_commands" -a ls      -d 'List all claudebox containers'
complete -c cb -f -n "not __fish_seen_subcommand_from $cb_commands" -a destroy -d 'Remove a container'
complete -c cb -f -n "not __fish_seen_subcommand_from $cb_commands" -a rm      -d 'Remove a container'
complete -c cb -f -n "not __fish_seen_subcommand_from $cb_commands" -a build   -d 'Build proxy and agent Docker images'
complete -c cb -f -n "not __fish_seen_subcommand_from $cb_commands" -a init    -d 'Initialize project for claudebox'
complete -c cb -f -n "not __fish_seen_subcommand_from $cb_commands" -a worktree -d 'Manage git worktrees'
complete -c cb -f -n "not __fish_seen_subcommand_from $cb_commands" -a wt      -d 'Manage git worktrees'
complete -c cb -f -n "not __fish_seen_subcommand_from $cb_commands" -a completion -d 'Print shell completion script'

# run flags
complete -c cb -f -n "__fish_seen_subcommand_from run" -l detach -s d -d 'Ensure box and exit without attaching a session'

# worktree subcommands
set -l wt_cmds create ls list merge rm remove prune
complete -c cb -f -n "__fish_seen_subcommand_from worktree wt; and not __fish_seen_subcommand_from $wt_cmds" -a create -d 'Create a new worktree'
complete -c cb -f -n "__fish_seen_subcommand_from worktree wt; and not __fish_seen_subcommand_from $wt_cmds" -a ls     -d 'List worktrees'
complete -c cb -f -n "__fish_seen_subcommand_from worktree wt; and not __fish_seen_subcommand_from $wt_cmds" -a list   -d 'List worktrees'
complete -c cb -f -n "__fish_seen_subcommand_from worktree wt; and not __fish_seen_subcommand_from $wt_cmds" -a merge  -d 'Merge worktree branch'
complete -c cb -f -n "__fish_seen_subcommand_from worktree wt; and not __fish_seen_subcommand_from $wt_cmds" -a rm     -d 'Remove a worktree'
complete -c cb -f -n "__fish_seen_subcommand_from worktree wt; and not __fish_seen_subcommand_from $wt_cmds" -a remove -d 'Remove a worktree'
complete -c cb -f -n "__fish_seen_subcommand_from worktree wt; and not __fish_seen_subcommand_from $wt_cmds" -a prune  -d 'Remove all merged worktrees'

# branch completion for worktree merge/rm/remove
function __cb_wt_branches
    git worktree list --porcelain 2>/dev/null | awk '/^branch/ {sub("refs/heads/",""); print $2}'
end
complete -c cb -f -n "__fish_seen_subcommand_from worktree wt; and __fish_seen_subcommand_from merge rm remove" -a "(__cb_wt_branches)"

# container name completion for destroy/rm/exec
function __cb_containers
    cb list 2>/dev/null | awk 'NR>1 {print $1}'
end
complete -c cb -f -n "__fish_seen_subcommand_from destroy rm; and not __fish_seen_subcommand_from $wt_cmds" -a "(__cb_containers)"
complete -c cb -f -n "__fish_seen_subcommand_from exec" -a "(__cb_containers)"

# completion shell names
complete -c cb -f -n "__fish_seen_subcommand_from completion" -a "bash zsh fish"

# Also register for the claudebox command name
complete -c claudebox -w cb
`

// CompletionCommand prints a shell completion script to stdout.
// Returns 1 with usage if the shell is not recognized.
func CompletionCommand(shell string) int {
	switch shell {
	case "bash":
		fmt.Print(bashCompletion)
		return 0
	case "zsh":
		fmt.Print(zshCompletion)
		return 0
	case "fish":
		fmt.Print(fishCompletion)
		return 0
	default:
		fmt.Fprintf(os.Stderr, "Usage: cb completion [bash|zsh|fish]\n")
		return 1
	}
}
