package main

import (
	"cmp"
	"context"
	"flag"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/cr2007/go-opendisplay/dither"
)

// completionCmd is not in commands, so the main help and the shell do not list it.
const completionSummary = "Print a shell completion script."

var completionCmd = &command{
	name: "completion", args: "bash|zsh|fish", nargs: 1,
	summary: completionSummary,
	details: `The script completes the commands, the flags, the flag values, the
image and JSON files, and the addresses of the key files. Install it:
  bash:  dir=${XDG_DATA_HOME:-$HOME/.local/share}/bash-completion/completions
         mkdir -p $dir && opendisplay completion bash > $dir/opendisplay.bash
  zsh:   opendisplay completion zsh > DIR/_opendisplay
         (DIR is a directory in $fpath; run compinit after you set fpath)
  fish:  opendisplay completion fish > ~/.config/fish/completions/opendisplay.fish`,
	examples: []string{"opendisplay completion bash", "opendisplay completion fish"},
	flags: func(fs *flag.FlagSet) func(context.Context, []string, opener) error {
		return func(_ context.Context, args []string, _ opener) error {
			var script string
			switch args[0] {
			case "bash":
				script = bashScript()
			case "zsh":
				script = zshScript()
			case "fish":
				script = fishScript()
			default:
				return usagef("unknown shell %q: use bash, zsh or fish", args[0])
			}
			_, err := fmt.Fprint(stdout, script)
			return err
		}
	},
}

// flagValues are the values that a flag takes, from the code that checks them.
var flagValues = map[string][]string{
	"dither":   ditherModes(),
	"fit":      slices.Sorted(maps.Keys(fitModes)),
	"refresh":  refreshModes,
	"instance": steps(0, maxBuzzers, 1),
	"rotate":   steps(0, 360, 90),
}

// ditherModes returns the names that dither.ParseMode accepts.
func ditherModes() []string {
	var names []string
	for m := dither.Mode(0); ; m++ {
		if _, err := dither.ParseMode(m.String()); err != nil {
			return names
		}
		names = append(names, m.String())
	}
}

func steps(from, to, step int) []string {
	var s []string
	for i := from; i < to; i += step {
		s = append(s, strconv.Itoa(i))
	}
	return s
}

// compFlag is a flag and the way its value completes.
type compFlag struct {
	name, desc string
	kind       string   // "bool" (no value), "list", "file", "device" or "text"
	values     []string // for "list"
}

// compFlags returns the flags of c, as parse defines them.
func compFlags(c *command) []compFlag {
	fs := flag.NewFlagSet(c.name, flag.ContinueOnError)
	if c.link {
		deviceFlags(fs)
	}
	c.flags(fs)
	var out []compFlag
	fs.VisitAll(func(f *flag.Flag) {
		name, usage := flag.UnquoteUsage(f)
		cf := compFlag{name: f.Name, desc: strings.Join(strings.Fields(usage), " "), kind: "text"}
		switch b, _ := f.Value.(interface{ IsBoolFlag() bool }); {
		case b != nil && b.IsBoolFlag():
			cf.kind = "bool"
		case flagValues[f.Name] != nil:
			cf.kind, cf.values = "list", flagValues[f.Name]
		case strings.HasPrefix(name, "FILE"):
			cf.kind = "file"
		case name == "ADDRESS":
			cf.kind = "device"
		}
		out = append(out, cf)
	})
	return out
}

// argExts returns the extensions for the argument of c as "png|jpg", "" for
// any file, or "-" when c takes no argument.
func argExts(c *command) string {
	if c.nargs == 0 {
		return "-"
	}
	return strings.Join(c.exts, "|")
}

func flagNames(c *command) string {
	var s []string
	for _, f := range compFlags(c) {
		s = append(s, "-"+f.name)
	}
	return strings.Join(s, " ")
}

// valueCases groups the "COMMAND -FLAG" pairs that take a value by the code
// that completes the value. action returns that code for a flag.
func valueCases(action func(compFlag) string) (order []string, pairs map[string][]string) {
	pairs = map[string][]string{}
	for _, c := range commands {
		for _, f := range compFlags(c) {
			if f.kind == "bool" {
				continue
			}
			a := action(f)
			if pairs[a] == nil {
				order = append(order, a)
			}
			pairs[a] = append(pairs[a], `"`+c.name+" -"+f.name+`"`)
		}
	}
	return order, pairs
}

var shells = "bash zsh fish"

// Bash: complete -F, compgen and compopt are in the Bash manual,
// https://www.gnu.org/software/bash/manual/html_node/Programmable-Completion-Builtins.html
// COMP_WORDS, COMP_CWORD and COMP_WORDBREAKS are in
// https://www.gnu.org/software/bash/manual/html_node/Bash-Variables.html
// The user directory and the opendisplay.bash name are in the bash-completion FAQ,
// https://github.com/scop/bash-completion/blob/main/README.md#faq
const bashHead = `# bash completion for opendisplay.
# Install for one user. bash-completion loads the file on demand:
#   dir=${XDG_DATA_HOME:-$HOME/.local/share}/bash-completion/completions
#   mkdir -p "$dir" && opendisplay completion bash > "$dir/opendisplay.bash"

# _opendisplay_reply adds the words in $1 that start with $cur.
_opendisplay_reply() {
    local IFS=$' \t\n'
    COMPREPLY+=($(compgen -W "$1" -- "$cur"))
}

# _opendisplay_files adds the directories and the files with the extensions
# in $1 ("png|jpg"). An empty $1 adds all files.
_opendisplay_files() {
    local f
    compopt -o filenames 2>/dev/null
    while IFS= read -r f; do
        if [[ -z $1 || -d $f || $f =~ \.($1)$ ]]; then
            COMPREPLY+=("$f")
        fi
    done < <(compgen -f -- "$cur")
}

# _opendisplay_devices adds the addresses of the key files.
_opendisplay_devices() {
    local f n
    for f in ~/.config/go-opendisplay/keys/*.key; do
        n=${f##*/}
        n=${n%.key}
        [[ $n =~ ^[0-9A-Fa-f]{12}$ ]] || continue
        _opendisplay_reply "${n:0:2}:${n:2:2}:${n:4:2}:${n:6:2}:${n:8:2}:${n:10:2}"
    done
}

_opendisplay() {
    local words=() cword=0 i
    # COMP_WORDBREAKS splits AA:BB into AA, : and BB. Join them again.
    for ((i = 0; i < ${#COMP_WORDS[@]}; i++)); do
        if ((i > 0)) && [[ ${COMP_WORDS[i]} == : || ${COMP_WORDS[i-1]} == : ]]; then
            words[${#words[@]}-1]+=${COMP_WORDS[i]}
        else
            words+=("${COMP_WORDS[i]}")
        fi
        ((i == COMP_CWORD)) && cword=$((${#words[@]} - 1))
    done
    local cur=${words[cword]} prev=${words[cword-1]} cmd=${words[1]}
    COMPREPLY=()
`

func bashScript() string {
	var b strings.Builder
	names := strings.Join(cmdNames(false), " ")
	b.WriteString(bashHead)
	fmt.Fprintf(&b, `    if ((cword == 1)); then
        _opendisplay_reply "%s help completion"
    elif [[ $cmd == help ]]; then
        ((cword == 2)) && _opendisplay_reply "%s completion"
    elif [[ $cmd == completion ]]; then
        ((cword == 2)) && _opendisplay_reply "%s"
    else
        case "$cmd $prev" in
`, names, names, shells)
	order, pairs := valueCases(func(f compFlag) string {
		switch f.kind {
		case "list":
			return `_opendisplay_reply "` + strings.Join(f.values, " ") + `"`
		case "file":
			return "_opendisplay_files"
		case "device":
			return "_opendisplay_devices"
		}
		return ":"
	})
	for _, a := range order {
		fmt.Fprintf(&b, "        %s) %s ;;\n", strings.Join(pairs[a], "|"), a)
	}
	b.WriteString("        *)\n            if [[ $cur == -* ]]; then\n                case $cmd in\n")
	for _, c := range commands {
		fmt.Fprintf(&b, "                %s) _opendisplay_reply %q ;;\n", c.name, flagNames(c))
	}
	b.WriteString("                esac\n            else\n                case $cmd in\n")
	for _, c := range commands {
		if e := argExts(c); e == "-" {
			fmt.Fprintf(&b, "                %s) _opendisplay_reply %q ;;\n", c.name, flagNames(c))
		} else {
			fmt.Fprintf(&b, "                %s) _opendisplay_files '%s' ;;\n", c.name, e)
		}
	}
	b.WriteString(`                esac
            fi
            ;;
        esac
    fi
    # Readline replaces only the text after the last colon.
    if [[ $cur == *:* && $COMP_WORDBREAKS == *:* ]]; then
        local p=${cur%"${cur##*:}"}
        COMPREPLY=("${COMPREPLY[@]#"$p"}")
    fi
}
complete -F _opendisplay opendisplay
`)
	return b.String()
}

// Zsh: #compdef, fpath, compinit and _files -g are in
// https://zsh.sourceforge.io/Doc/Release/Completion-System.html
// words, CURRENT and compadd are in
// https://zsh.sourceforge.io/Doc/Release/Completion-Widgets.html
// The (N) qualifier and the :t and :r modifiers are in
// https://zsh.sourceforge.io/Doc/Release/Expansion.html
const zshHead = `#compdef opendisplay
# zsh completion for opendisplay.
# Install: put the file in a directory of $fpath, then run compinit. For example:
#   mkdir -p ~/.zfunc && opendisplay completion zsh > ~/.zfunc/_opendisplay
# and in ~/.zshrc, before compinit:
#   fpath=(~/.zfunc $fpath)
#   autoload -Uz compinit && compinit

# _opendisplay_devices adds the addresses of the key files.
_opendisplay_devices() {
    local f n
    for f in ~/.config/go-opendisplay/keys/*.key(N); do
        n=${f:t:r}
        [[ $n =~ '^[0-9A-Fa-f]{12}$' ]] || continue
        compadd -- ${n[1,2]}:${n[3,4]}:${n[5,6]}:${n[7,8]}:${n[9,10]}:${n[11,12]}
    done
}

_opendisplay() {
    local cmd=${words[2]} cur=${words[CURRENT]} prev=${words[CURRENT-1]}
`

func zshScript() string {
	var b strings.Builder
	names := strings.Join(cmdNames(false), " ")
	b.WriteString(zshHead)
	fmt.Fprintf(&b, `    if (( CURRENT == 2 )); then
        compadd -- %s help completion
    elif [[ $cmd == help ]]; then
        (( CURRENT == 3 )) && compadd -- %s completion
    elif [[ $cmd == completion ]]; then
        (( CURRENT == 3 )) && compadd -- %s
    else
        case "$cmd $prev" in
`, names, names, shells)
	order, pairs := valueCases(func(f compFlag) string {
		switch f.kind {
		case "list":
			return "compadd -- " + strings.Join(f.values, " ")
		case "file":
			return "_files"
		case "device":
			return "_opendisplay_devices"
		}
		return ":"
	})
	for _, a := range order {
		fmt.Fprintf(&b, "        (%s) %s ;;\n", strings.Join(pairs[a], "|"), a)
	}
	b.WriteString("        (*)\n            if [[ $cur == -* ]]; then\n                case $cmd in\n")
	for _, c := range commands {
		fmt.Fprintf(&b, "                (%s) compadd -- %s ;;\n", c.name, flagNames(c))
	}
	b.WriteString("                esac\n            else\n                case $cmd in\n")
	for _, c := range commands {
		switch e := argExts(c); e {
		case "-":
			fmt.Fprintf(&b, "                (%s) compadd -- %s ;;\n", c.name, flagNames(c))
		case "":
			fmt.Fprintf(&b, "                (%s) _files ;;\n", c.name)
		default:
			fmt.Fprintf(&b, "                (%s) _files -g '*.(%s)' ;;\n", c.name, e)
		}
	}
	b.WriteString(`                esac
            fi
            ;;
        esac
    fi
}

# compinit autoloads this file as the body of _opendisplay. Run it then, not on source.
if [[ $funcstack[1] == _opendisplay ]]; then
    _opendisplay "$@"
fi
`)
	return b.String()
}

// Fish: the completions directory is in
// https://fishshell.com/docs/current/completions.html
// complete -c -n -o -a -d -f -F -r -x and -C are in
// https://fishshell.com/docs/current/cmds/complete.html
// A glob that matches nothing in a for loop gives no words, see
// https://fishshell.com/docs/current/language.html#wildcards-globbing
const fishHead = `# fish completion for opendisplay.
# Install: opendisplay completion fish > ~/.config/fish/completions/opendisplay.fish

# __opendisplay_devices prints the addresses of the key files.
function __opendisplay_devices
    for f in ~/.config/go-opendisplay/keys/*.key
        set -l n (string replace -r '.*/(.*)\.key$' '$1' -- $f)
        string match -qr '^[0-9A-Fa-f]{12}$' -- $n; or continue
        string replace -ar '(..)(?!$)' '$1:' -- $n
    end
end

# __opendisplay_files prints the directories and the files with the
# extensions in $argv that start with the current token.
function __opendisplay_files
    set -l tok (commandline -ct)
    for f in $tok*
        if test -d $f
            echo $f/
        else if string match -qr -- '\.('(string join '|' $argv)')$' $f
            echo $f
        end
    end
end

complete -c opendisplay -f
`

func fishScript() string {
	var b strings.Builder
	b.WriteString(fishHead)
	names := strings.Join(cmdNames(false), " ")
	fmt.Fprintf(&b, "\nfunction __opendisplay_needs_command\n    not __fish_seen_subcommand_from %s help completion\nend\n\n", names)
	top := "__opendisplay_needs_command"
	for _, c := range commands {
		fmt.Fprintf(&b, "complete -c opendisplay -n '%s' -a %s -d %s\n", top, c.name, fishQuote(c.summary))
	}
	fmt.Fprintf(&b, "complete -c opendisplay -n '%s' -a help -d 'Show the help of a command.'\n", top)
	fmt.Fprintf(&b, "complete -c opendisplay -n '%s' -a completion -d %s\n", top, fishQuote(completionSummary))
	fmt.Fprintf(&b, "complete -c opendisplay -n '__fish_seen_subcommand_from help' -a '%s completion'\n", names)
	fmt.Fprintf(&b, "complete -c opendisplay -n '__fish_seen_subcommand_from completion' -a '%s'\n", shells)
	for _, c := range commands {
		cond := "complete -c opendisplay -n '__fish_seen_subcommand_from " + c.name + "'"
		for _, f := range compFlags(c) {
			arg := map[string]string{
				"bool": "", "text": " -x", "file": " -r -F",
				"device": " -x -a '(__opendisplay_devices)'",
				"list":   " -x -a '" + strings.Join(f.values, " ") + "'",
			}[f.kind]
			fmt.Fprintf(&b, "%s -o %s%s -d %s\n", cond, f.name, arg, fishQuote(f.desc))
		}
		switch e := argExts(c); e {
		case "-":
		case "":
			fmt.Fprintf(&b, "%s -F\n", cond)
		default:
			fmt.Fprintf(&b, "%s -a '(__opendisplay_files %s)'\n", cond, strings.ReplaceAll(e, "|", " "))
		}
	}
	return b.String()
}

// fishQuote quotes s for fish: in single quotes only \ and ' need a backslash.
func fishQuote(s string) string {
	return "'" + strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(cmp.Or(s, " ")) + "'"
}
