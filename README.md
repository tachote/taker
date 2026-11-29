# taker

Evidence that explains itself: publication-ready screenshots of code, HTTP exchanges and terminal sessions, and narrated walk-through videos made from them. For security audits, SAST pipelines, MCP servers and AI agents.

![A narrated flow: the code is walked line by line with its variables beside it, then the exchange and the server's log](assets/example-trace.gif)

One JSON spec plays the whole finding: the code stepped through like a debugger with a Variables panel, the request sent and its response walked line by line, the terminal typed, and a recap card. It writes a WebM, MP4 or GIF, one clean PNG per stage, captions and a one-sheet storyboard.

| Code | HTTP | Terminal |
|------|------|----------|
| ![Code](assets/example-highlight-context.png) | ![HTTP](assets/example-http.png) | ![Terminal](assets/example-term.png) |

```bash
taker auth.py -m "cursor.execute" -c 4 -o code.png          # code, the marked lines with context
taker http -r request.http -s response.http -o http.png     # a request and its response
taker term session.txt -m "4812 rows" -o term.png           # a terminal session
taker frame page.png --url https://app.example.com/admin    # a screenshot in a browser window
taker trace app.py --call 'login("ana")' -o step.json       # a Python call's real lines and values, as a flow step
taker flow --example-spec > flow.json                       # a narrated video: start from the example
taker flow --spec flow.json -o flow.webm --storyboard flow.png --subtitles flow.vtt
```

`--voice auto` reads the narration aloud with the machine's own text-to-speech. A video carries a chapter per step (a player's chapter menu jumps to the request, the code or the effect), and `--html` wraps it in one offline page with captions and chapter buttons.

No browser, no Electron, no GUI: one self-contained binary with embedded fonts. Every frame of a video is cut from the same renders the PNGs are, so a video never shows what a screenshot would not.

---

## Installation

### Download binary (recommended)

Download the latest release for your platform from the [releases page](https://github.com/tachote/taker/releases). taker produces audit evidence, so verify the archive against the release's `checksums.txt` before you install it:

```bash
# Pick the archive for your platform:
#   taker_darwin_arm64.tar.gz   macOS (Apple Silicon)
#   taker_darwin_amd64.tar.gz   macOS (Intel)
#   taker_linux_amd64.tar.gz    Linux (x86_64)
#   taker_linux_arm64.tar.gz    Linux (arm64)
#   taker_windows_amd64.zip     Windows (x86_64)
ASSET=taker_darwin_arm64.tar.gz
BASE=https://github.com/tachote/taker/releases/latest/download

# Each step runs only if the previous one succeeded: a failed download or a
# checksum mismatch stops the install before anything is extracted.
# Linux: use `sha256sum --ignore-missing -c checksums.txt` instead of shasum.
curl -fLO "$BASE/$ASSET" &&
  curl -fLO "$BASE/checksums.txt" &&
  shasum -a 256 --ignore-missing -c checksums.txt &&
  tar xzf "$ASSET" taker &&
  sudo mv taker /usr/local/bin/
```

If the check prints `FAILED`, do not install: delete the archive and download it again.

On Windows, compare the `Get-FileHash -Algorithm SHA256 taker_windows_amd64.zip` output with the `taker_windows_amd64.zip` line in `checksums.txt`. Extract `taker.exe` only if the two hashes are identical; if they differ, delete the zip and do not run anything from it.

### go install

```bash
go install github.com/tachote/taker@latest
```

Requires Go 1.26 or newer. An older `go` with the default `GOTOOLCHAIN=auto` downloads the Go 1.26.11 toolchain that `go.mod` names and builds with it.

### Build from source

```bash
git clone https://github.com/tachote/taker
cd taker
go build -o taker .
```

---

## Features

- **VS Code Dark+ aesthetics** — window chrome with rounded corners, tab bar, gutter, syntax highlighting
- **Brand-colored file icons** — 260+ extensions and filenames (`Dockerfile`, `go.mod`, `.env`, `pom.xml`), each a real Nerd Fonts logo in its language color
- **11 built-in themes** — VS Code Dark+, Dracula, Nord, Catppuccin Mocha, GitHub Dark, GitHub Light, Gruvbox, One Dark, Monokai, Solarized Dark, Rosé Pine
- **A marked line is found at a glance** — besides the box around the marked text, the line gets a bar in the mark's colour at the pane's edge and a tint under its line number, in code, HTTP and terminal shots alike
- **Window chrome and shadow** — `--chrome window` adds a title bar with traffic lights and the file name centred; a soft shadow lifts the window off the canvas (`--no-shadow` for a flat one)
- **Line selection** — render only the lines you need (`1,5,10-20,30-40`), with gap bands stating how many lines were skipped
- **Context mode** — automatically include N lines around highlighted lines (`--context 5`)
- **Point at the finding, not the line** — mark a column range (`-H "7:63-85"`), paste the value itself (`-m "sk_live_4xT9mK2pQrN8vW1"`), or match a shape (`--mark-re "eyJ[A-Za-z0-9_-]+"`)
- **Redaction that declares itself** — `--redact` hides secrets under a black box and the footnote says how many regions were masked; `--redact-keep 4` leaves `sk_l…████` legible. Redact literals are scrubbed from the report's `command` and the PNG's metadata too — a hidden value never travels verbatim in the same file's provenance
- **Captions** — `-L` adds a strip stating what the image proves, drawn outside the window so it never reads as something the tool under test printed
- **Word wrap** — wrap long lines with continuation indicators; wraps automatically rather than cropping
- **HTTP evidence mode** — side-by-side Request / Response pane that mimics Burp Suite's message editor, so evidence reads like a Burp screenshot; also single-panel (`-r` or `-s` alone) and combined captures (`-f`, Burp "Save item" format)
- **Terminal evidence mode** — `taker exec -- id` runs a command and renders the prompt plus output under a terminal window; `taker term` renders a saved transcript
- **Animated, narrated walk-through** — `taker flow --spec flow.json` plays a finding step by step: the request is sent, the response streams in, the command is typed, and a narration card says what each moment shows, pointing at a mark with a callout, a spotlight or a zoom. As a GIF or a WebM, with the key frames as PNGs. Every frame is cut from fully redacted renders; nothing is re-rendered from partial text
- **Provenance built in** — every PNG embeds the command line, timestamp, version, input SHA-256 and source as text chunks (`tEXt`, or `iTXt` for a value that is not ASCII); `--json` reports the same fields
- **Preflight for agents** — `--dry-run` validates the whole render and reports the image's dimensions without writing it
- **Stdin support** — pipe code directly without creating a temp file; if nothing arrives on stdin within 300ms it fails as `usage` instead of hanging on an open pipe; a pipe closed with nothing in it fails as `input` (`stdin is empty`)
- **Self-contained binary** — JetBrains Mono and Symbols Nerd Font are embedded; no runtime dependencies

---

## Usage

### Code evidence

```
taker [file] [flags]
```

| Flag | Short | Default | Description |
|------|-------|---------|-------------|
| `--lang` | `-l` | auto | Language for syntax highlighting. A name taker does not know is warned, with the lexer used instead |
| `--lines` | `-n` | all | Lines to include, e.g. `1,5,10-20`. A range past the last line stops at it (`40-999999` means 40 to the end). Ignored, with a warning, when `--context` is set |
| `--first-line` | | 1 | Line number of the input's first line (use it when piping an excerpt) |
| `--git` | | — | Render the file `<rev>:<path>` out of the repository, e.g. `HEAD:src/auth/login.py` — the committed bytes, no textconv; a directory is refused (exit 3), a value without `<rev>:<path>` is a usage error (exit 2) |
| `--repo-dir` | | `.` | Repository directory for `--git` |
| `--highlight` | `-H` | — | Regions to highlight in red: `15`, `13,15`, `10-20`, or `15:20-45` for columns. Overlapping regions and marks draw as one box |
| `--mark` | `-m` | — | Highlight every occurrence of this text; a comma is part of it. Repeat `-m` for more |
| `--mark-re` | | — | Highlight every regex match. Repeatable; each value is one pattern, a comma included |
| `--max-marks` | | 0 (all) | Keep at most N matches per `--mark` literal, earliest first |
| `--redact` | | — | Hide every occurrence of this text under a black box. Repeatable; a comma splits the value in two (write `\,` to keep it). The value's parts between `-:=,/.;` and spaces (3 bytes or more) are also hidden where they stand as whole tokens, so a fragment a parser echoed is not left readable |
| `--redact-re` | | — | Hide every regex match under a black box. Repeatable; each value is one pattern, a comma included |
| `--redact-keep` | | 0 | Leave the first N characters of each `--redact` match visible (`4` → `sk_l…████`). A run where any match is N characters or shorter is refused (exit 2): that match would be drawn in full |
| `--label` | `-L` | — | Caption stating what the image proves |
| `--context` | `-c` | 0 | Include N context lines around each highlighted line |
| `--wrap` | `-w` | false | Wrap long lines at a column boundary |
| `--wrap-width` | | 100 | Column width when wrapping (implies `--wrap`; floor 20) |
| `--title` | `-t` | file name | Title shown in the tab bar |
| `--theme` | `-T` | `vscode-dark` | Color theme. `burp` is refused here (exit 2): it is for `taker http` only |
| `--chrome` | | `editor` | Window style: `editor` (bare pane) or `window` (title bar + traffic lights) |
| `--shadow` | | true | Drop shadow under the window; `--no-shadow` leaves it out |
| `--output` | `-o` | `output.png` | Output PNG path. Written atomically (temp file, then rename). A new file gets `0644` under your umask; an overwritten one keeps its mode. A directory that does not exist is a usage error (exit 2), and so is the input file itself, a symlink to it, or another spelling of its path |
| `--dry-run` | | | Validate and report without writing the PNG |
| `--list-themes` | | | Print available themes and exit |
| `--json` | | | Write a machine-readable report to stdout. Human messages stay on stderr |
| `--toon` | | | Same document in TOON — typically 25-40% fewer tokens than `--json` |

#### Examples

```bash
# Render a full file
taker auth.go -o evidence.png

# Highlight a specific vulnerability (line 42)
taker auth.py -H 42 -o evidence.png

# Box the secret itself — no column counting
taker auth.py -m "sk_live_4xT9mK2pQrN8vW1" -o evidence.png

# Or give the columns explicitly
taker auth.py -H "42:18-41" -o evidence.png

# Hide a live secret but keep the image honest: the box says where it was and
# the footnote declares the count
taker auth.py --redact "sk_live_4xT9mK2pQrN8vW1" --redact-keep 6 -o evidence.png

# Mark a pattern — every bearer-shaped token, not one pasted literal
taker auth.py --mark-re "Bearer [A-Za-z0-9_.-]+" -o evidence.png

# Caption it so the image explains itself in the report
taker auth.py -m "sk_live_4xT9mK2pQrN8vW1" \
  -L "SOLTAU-005 · client secret hardcoded in the mobile build" -o evidence.png

# Highlight with 5 lines of context — ideal for SAST/AI agents
taker auth.py -H 42 -c 5 -o evidence.png

# Render just the vulnerable function out of a 2000-line file, with the gutter
# still showing the real line numbers
sed -n '500,515p' auth.py \
  | taker --first-line 500 -m "sk_live_4xT9mK2pQrN8vW1" -c 3 -o evidence.png

# Render the code as it is in a revision, with no copy of it in between. The
# image carries the file and the commit it came from.
taker --git 9f344fad66cf0387436a3bf0628b44756ce7abfe:src/auth/login.py \
  -H 172 -c 6 -o evidence.png

# Non-contiguous lines with gap indicator
taker config.go -n "1-10,45-60" -H "52,57" -o evidence.png

# Wrap long lines (e.g. YAML with inline comments)
taker application.yml -H "13,15" -c 4 -w -o evidence.png

# From stdin
cat vuln.js | taker -l javascript -t "vuln.js" -H 8 -o evidence.png

# Dracula theme
taker secrets.py -H 15 -T dracula -o evidence.png
```

The four images below come from the fixtures in [`assets/`](assets/); `assets/regen.sh` runs these exact commands in that directory, so each command, its picture and the picture's embedded provenance agree.

**Highlight + context (VS Code Dark+):**

```bash
taker auth.py -m "cursor.execute" -c 4 -o example-highlight-context.png
```

![Highlight with context](assets/example-highlight-context.png)

**Dracula theme, two marks found by content:**

```bash
taker upload.go -m "io.ReadAll" -m "filepath.Join" -c 3 -T dracula -o example-dracula.png
```

![Dracula theme](assets/example-dracula.png)

**Catppuccin Mocha, line selection plus a content mark:**

```bash
taker settings.py -n "1-14" -m "DEBUG = True" -T catppuccin-mocha -o example-catppuccin.png
```

![Catppuccin Mocha](assets/example-catppuccin.png)

### HTTP evidence

```
taker http [-r <request-file>] [-s <response-file>] | -f <capture-file> [flags]
```

Renders a side-by-side Request / Response pair in one window, in the palette of a proxy's message editor: each pane has a title with a badge (the request's method; the response's status, green for 2xx, amber for 1xx and 3xx, red for 4xx and 5xx), numbered lines with room to breathe, and wrapped rows left unnumbered. Headers are near-monochrome with only the body colored. The window has rounded corners and a soft shadow, like a code or terminal shot. There are no view tabs (`Pretty | Raw | Hex`): they said nothing about the evidence. `--flat` writes the bare panes, with no window and no badges, as a flow shows them.

| Flag | Description |
|------|-------------|
| `-r` | File containing the raw HTTP request |
| `-s` | File containing the raw HTTP response |
| `-f` | One file holding request **and** response (Burp "Save item"). Give either `-f` or `-r`/`-s`, not both (exit 2) |
| `--hr` | Regions to highlight in the request: `8-9`, or `8:20-45` for columns |
| `--hs` | Regions to highlight in the response: `4`, or `4:12-60` for columns |
| `--mark` / `-m` | Highlight every occurrence of this text in either panel; a comma is part of it. Repeat `-m` for more |
| `--mark-re` | Highlight every regex match in either panel. Repeatable; each value is one pattern |
| `--max-marks` | Keep at most N matches per `--mark` literal, earliest first |
| `--redact` | Hide every occurrence of this text under a black box. Repeatable; commas and parts as in code evidence |
| `--redact-re` | Hide every regex match under a black box. Repeatable |
| `--redact-keep` | Leave the first N characters of each `--redact` match visible; refused (exit 2) when a match is N characters or shorter |
| `--label` / `-L` | Caption stating what the image proves |
| `--nr` | Lines to include from the request, e.g. `1-20`; a range past the end stops at the last line |
| `--ns` | Lines to include from the response, e.g. `1-30` |
| `-c` | Include N context lines around each highlighted line; in a panel with highlights it overrides `--nr`/`--ns`, with a warning |
| `--wrap-width` | Columns per panel (default: 90, minimum 20) |
| `--flat` | The bare panes: no window frame or shadow, no method and status badges |
| `-o` | Output PNG path (default: `output.png`); never one of the input files (exit 2) |
| `--dry-run` | Validate and report without writing the PNG |
| `--json` | Machine-readable report on stdout; human messages stay on stderr |
| `--toon` | Same document in TOON — typically 25-40% fewer tokens than `--json` |

There is no `-T` here. HTTP evidence always renders in the Burp palette: a reader recognises a proxy capture at a glance, and a Dracula-tinted *Request / Response* pair would read as another tool's.

`-c` only applies to a panel that has highlights, so a response-only finding still renders its request in full.

`-r` or `-s` may be given alone — a data leak is often the response by itself — and then the pane drops to a single panel with no splitter. `-f` reads one capture the way Burp's "Save item" writes it: request first, split on the response status line; a file that is not HTTP at all is an input error, and one with no response section renders the request with a warning. A trim or context crop that leaves out the request line (`POST /x HTTP/1.1`) or the response status line emits a warning, because that line names where the message went — the surface of the finding.

#### Examples

```bash
# Basic HTTP evidence
taker http -r request.http -s response.http -o evidence.png

# One Burp "Save item" file — no manual split into request/response
taker http -f capture.http -m "sessionid=42" -o evidence.png

# Response-only evidence (data leak)
taker http -s response.http --hs 7 -o evidence.png

# Mask the live bearer token in both panels; the footnote declares the count
taker http -r request.http -s response.http \
  --redact-re "eyJ[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+" -o evidence.png

# Highlight the credential leak line in request and the token in response
taker http -r request.http -s response.http --hr "7" --hs "7" -o evidence.png

# Wider panels for responses with long headers
taker http -r req.http -s res.http --wrap-width 110 -o evidence.png

# A long body: show 6 lines around the finding instead of all 3000
taker http -r req.http -s res.http --hs 1520 -c 6 -o evidence.png

# Response headers only
taker http -r req.http -s res.http --ns 1-30 -o evidence.png

# Box a value wherever it appears, in either panel, and caption the finding
taker http -r req.http -s res.http \
  -m "sk_live_4xT9mK2pQrN8vW1" -m "read:users write:admin" \
  -L "SOLTAU-005 · client_secret in the body; returned token grants write:admin" \
  -o evidence.png
```

**Credential leak — highlighted request line 7, response line 7:**

```bash
taker http -r request.http -s response.http --hr 7 --hs 7 -o example-http.png
```

![HTTP evidence](assets/example-http.png)

**Request file format** (`request.http`):
```
POST /oauth2/token HTTP/2
Host: auth.example.com
Content-Type: application/x-www-form-urlencoded

grant_type=client_credentials&client_secret=EXPOSED_SECRET
```

An HTTP/2 request copied in pseudo-header form (DevTools, HTTP/2 proxies),
with no request line, is accepted too: its first line is `:method:`,
`:path:`, `:authority:` or `:scheme:`.

**Response file format** (`response.http`):
```
HTTP/2 200 OK
Content-Type: application/json

{"access_token": "eyJ..."}
```

### Terminal evidence

```
taker exec [flags] -- <command> [args...]
taker exec [flags] --sh '<pipeline>'
taker term <transcript-file> [flags]
```

The canonical evidence of a command-injection finding is the command and its output — `$ id` answering `uid=33(www-data)`. `taker exec` runs the command itself, prepends the `$ prompt` line, and renders the transcript under a terminal title bar (no source-line gutter); `taker term` draws a transcript you already captured. Tabs expand to 8-column stops, as in a terminal, so a `ps` or `ls -l` table keeps its columns. Command lines are drawn with shell highlighting: the `$ ` in prompt green, then the command name, flags, strings, variables, operators and redirections in the theme's colours (the line `taker exec` ran, and every transcript line that starts with `$ ` in `taker term`). Only colours change; the text, marks and redaction boxes stay where they were.

A saved session renders the same way, with nothing run:

```bash
taker term cards-session.txt -m "4812 rows" -o example-term.png
```

![Terminal evidence](assets/example-term.png)

**Put taker's flags before `--`.** Everything after `--` belongs to the command: `taker exec -- id -o rce.png` runs `id -o rce.png` and writes `output.png` (taker warns). Without `--`, one of exec's own flags inside the command (`taker exec id -o x.png`) is refused (exit 2) instead of guessed at, and an unknown flag in front of the command (`taker exec --bogus`) is a usage error that names it. The command's own flags (`head -n 2`, `grep -v`) are never taken for taker's.

The prompt line is the argv shell-quoted, so it pastes back as the same command (`$ grep -c 'func main' a.go`); `--sh` lines are drawn as typed. The exit status lands in the footnote (`exit 0`, `exit 1`, `killed by SIGSEGV`, `killed after Ns` when `--timeout` stopped it), so a non-zero result is documented, not hidden. The status is the command's own: a background process it leaves holding the output is given 2 more seconds, then killed with the command's process group, and the footnote adds `output cut 2s later`. Output past 10000 lines or 4 MiB cannot render under the 32000px cap, so `taker exec` kills the command and refuses (exit 4) instead of drawing a cut transcript; pipe it through `head`.

**`taker exec`**

| Flag | Short | Default | Description |
|------|-------|---------|-------------|
| `--sh` | | — | Run the string through `sh -c` (pipes, redirections, quoting); mutually exclusive with a command after `--` |
| `--timeout` | | 15 | Kill the command after this many seconds (1 to 9223372036) |
| `--output` | `-o` | `output.png` | Output PNG path |
| `--label` | `-L` | — | Caption stating what the image proves |
| `--mark` | `-m` | — | Highlight every occurrence of this text in the output; a comma is part of it. Repeat `-m` for more |
| `--mark-re` | | — | Highlight every regex match. Repeatable |
| `--max-marks` | | 0 (all) | Keep at most N matches per `--mark` literal |
| `--redact` / `--redact-re` / `--redact-keep` | | — | Mask the output the same way as code evidence; the masking also covers the prompt line and the recorded command. A needle that shell-quoting would split in the prompt line (one holding both `'` and one of `"`, `$`, a backtick, `\` or `!`) is refused (exit 2); use `--sh`. So is a `--redact-re` that matches a word of the command but not the drawn line `$ <command>`, such as one anchored with `^` or `$`; anchor on `\b` instead |
| `--wrap-width` | | 80 | Columns per row before output wraps (minimum 20) |
| `--theme` | `-T` | `vscode-dark` | Color theme (`burp` is refused) |
| `--title` | `-t` | `Terminal` | Title shown in the window bar |
| `--chrome` | | `window` | Window style: `window` (title bar, like a terminal) or `editor` |
| `--shadow` | | true | Drop shadow under the window; `--no-shadow` leaves it out |
| `--dry-run` | | | Run the command and validate without writing the PNG |
| `--json` | | | Machine-readable report on stdout |
| `--toon` | | | Same document in TOON — typically 25-40% fewer tokens than `--json` |

**`taker term`** takes the same flags except `--sh` and `--timeout`, and its `-o` must not name the transcript (exit 2). Neither mode has `--lines` or `--context`: trim the transcript itself (`head`, `tail`, `sed -n`) before you render it. A transcript too tall to render is refused with that recipe in the report's `help`.

```bash
# Run the proof command and keep its output, exit code included
taker exec -o rce.png -- id
taker exec --sh 'curl -s http://internal:8080/actuator/env | head' -o ssrf.png
taker exec --timeout 5 -o port-open.png -- nc -nv 10.0.0.9 443

# Render a transcript captured during the test window
taker term ./loot/nmap-scan.txt -m "open" -o ports.png
```

### Trace a Python call

```
taker trace <file.py> --call '<call>' [flags]
```

`taker trace` runs a Python call under a tracer and writes the code step of a flow from what happened: the lines the call ran, in order (into a function it calls and back), each with the values it found new or changed, as a debugger's watch would show on arriving there. The values are read from the run, not typed.

```bash
taker trace cards.py --call 'get_cards(" 42 ")' -o step.json
```

The document holds `step` (a `snap` step: `file`, `lines`, and one silent beat per stop with its `line` and `vars`), the call's `result` and the number of `stops`. Give each beat its `text`, paste `step` into a flow's `steps`, and the trace plays with the Variables panel. What the traced code prints is not in the document.

| Flag | Default | Description |
|------|---------|-------------|
| `--call` | | The call, as Python, evaluated in the file's namespace (required) |
| `--max` | `30` | Most stops recorded (1 to 200); a loop is cut there, with a warning |
| `--timeout` | `20` | Seconds before the run is killed |
| `--python` | `python3` | The interpreter |
| `-o` | `-` | Where to write the JSON; `-` is stdout |

Like `taker exec`, it runs what you name, once, on your machine: trace code you trust. A flow spec still runs nothing, and once the values are in a spec they are text you can edit, so the flow's report marks them `vars_asserted` like any other. Other languages: write the stops by hand (`line`, `vars`).

### Browser frame

```
taker frame <screenshot.png> --url <address> [flags]
```

A screenshot of a page says little without its address. `taker frame` sets a PNG in a browser window with the address in its bar (the host strong, the scheme and the path muted; a long one is cut to fit). The PNG's pixels are copied as they are. The address is your statement of where the page was: taker does not read it from the image, and the report says so. A taker PNG's redaction count carries over to the frame; another PNG gets a warning that taker did not check it.

| Flag | Description |
|------|-------------|
| `--url` | The address the bar shows (required; no spaces or control characters) |
| `-T` / `--theme` | Theme of the window (default: `vscode-dark`) |
| `-o` | Output PNG path (default: `output.png`); never the input (exit 2) |
| `--dry-run` | Validate and report without writing the PNG |
| `--json` / `--toon` | Machine-readable report |

In a flow, an `image` step takes `url` for the same frame.

### Flow (animated evidence)

```
taker flow --spec <flow.json> [flags] -o <file.gif|file.webm|file.mp4>
taker flow <step.png> <step.png> [<step.png>...] [--say TEXT ...] [flags] -o <file.gif|file.webm|file.mp4>
```

A finding often takes more than one picture: the request that sends the stolen token, the response that hands back an admin scope, the command that proves the access. `taker flow` turns them into one animated GIF (or a WebM, for upload forms that refuse GIF) that walks through them in order and says, under each step, what the viewer is looking at. The request is written out, its `Send` button is pressed, a curved arrow carries it into the response body while the chip counts the milliseconds up to `200 OK · 143 ms`, the response streams in, the marks pop with lettered badges, and a command is typed before its output appears. A beat of narration can point at a mark: a callout bubble beside it, the rest of the evidence dimmed, or a zoom on it. An intro card can open the flow and an outro card recap each stage's impact under a verdict. With a verdict, the last beat that points at the evidence is the climax: at its peak the band's last circle and the progress bar turn red, and stay red while the view eases back to the whole exchange before the outro. The verdict is never drawn over the evidence: it comes in on the outro card, in a red block, once the recap's rows are in. The band at the top names the steps and says how many regions are redacted; a sent request can take two of its circles, one for the request and one for the response.

**The safety rule.** Every frame is built only from pixels of images rendered by the normal pipeline, with all redaction applied. A step is rendered three times with the same layout — as its command would write it, without marks, and with its rows empty — and an animation only shows whole rows, or the part of a row left of a character boundary, from those renders. Nothing is re-rendered from partial text, so a secret that `--redact-re` hides only when it is whole never appears half-typed: its cells show the empty row and then the black box. The narration is scrubbed the same way: a redacted value in a `say` line becomes a box on screen and `<redacted S1>` in the report. In a flow each hidden value gets a tag, `S1`, `S2`..., in the order it first appears (a step's evidence, then its narration), never derived from the value; every box that hides it, in the panes and in the narration, is drawn as an opaque grey box with a faint 45° hatch over the render's black box, its tag inside, so the viewer can tell that the token sent in step 3 is the one returned in step 2 without seeing either. A tag already named, written as a word in a later beat (`with the same token, S2, ...`), is drawn as that value's box too, and the description spells it `[redactado S2]`; a word the flow has not named (`S9`, `S2a`) stays text. A value left in the clear, as real evidence leaves it, is linked instead: a long value (16 characters or more, with a letter and a digit) that one step shows and a later step draws again, such as a token returned and then sent, gets a dashed blue underline in both, and the later step's pane says `valor del paso 2` / `value from step 2` at the right of its title bar. The description says it too, after the endpoint: `(GET /v1/admin/users, 200 OK, valor del paso 2)`. At most 3 values are linked; a redacted value is not, since its tag already says it. Before matching, narration, labels and the title go through the same normalization as the inputs (ANSI codes stripped, zero-width and format characters such as ZWSP and soft hyphen deleted, accents composed), and each `redact` literal is matched both as typed and normalized; an invisible character, or an accent typed another way, does not let a value through. The narration boxes the whole value even with `redact_keep`; a callout is narration and is boxed the same way. The title, the labels and the cards' text (`intro.summary`, `impact`, `outro.verdict`) are drawn where no box can go, so one that holds a redacted value is refused (exit 2) without echoing it. Badges, callouts, the spotlight and the cards are chrome drawn over the composed frame; a zoom scales the composed, already redacted pixels and never renders text again.

#### Agent workflow

1. `taker flow --example-spec > flow.json` prints a complete spec to start from; `taker flow --spec-help` lists every key with its type and default.
2. Point each step at its evidence (a capture, a transcript, a source file), say what the step proves, and put every secret in `redact` or `redact_re`.
3. `taker flow --spec flow.json -o poc.gif --dry-run --json` builds the GIF without writing it. A wrong spec is refused before anything renders, with every problem found in one pass: each has its JSON path, what is wrong, and the fix for that key — its valid values or a snippet (`steps[0].reponse: unknown key (did you mean "response"?)`, exit 2; `steps[1].request: stat req.http: no such file or directory`, exit 3). The text output lists them all; `--json` carries them as `error.issues[]` (`{path, message, help}`). Words people reach for are suggested too: `narration` → `say`, `type` → `kind`, `stpes` → `steps`. A problem that hides the next one (a step with no kind has no keys to check) still stops that part of the check.
4. Read the report: each step's `phases` say when every beat of narration plays, `sources` give the hash of each input, `description` is a caption for the evidence slot (at most 500 characters, one numbered part per stage, built from the scrubbed narration and the verdict; an http stage names its endpoint or status, `Paso 1 Petición (POST /oauth2/token): ...`; when it runs long the stages are cut, never the verdict), each phase names its `stage`, and `warnings` say when a needle matched nothing, when one pass runs past 45 s (or past the spec's `target_s`, naming the longest beats) or past 60 s, and when an outro has no `impact` line to show. `notes` say what the video could show and does not (an http step without `elapsed_ms`: the proxy or the HAR records it, and the status chip would show it).

   A dry run adds `pacing`: per step and per beat, `typed_ms` (the narrator typing it), `read_ms` (the hold to read it), `start_ms`/`end_ms` on the video's timeline, and `extends_step` when the step waits for the beat; `total_ms`, `intro_ms` and `outro_ms` place the rest. The numbers come from the plan the renderer plays.

   `upload_plan` lists the evidence slots to fill, each `{slot, path, description, command}` with a ready `fluidattacks-cli evidence-upload <finding-id> --slot ... --file '...' --description '...'` (single-quoted for a shell; `<finding-id>` is yours to fill). `ANIMATION` takes the WebM; for a GIF the entry names the WebM to render first, since an evidence slot takes PNG and WebM only. `EVIDENCE1` to `EVIDENCE5` take one keyframe per stage, in band order, without the intro and outro cards, each captioned with that stage's beats (at most 500 characters, plain ASCII separators). The plan is built from the keyframe list (each keyframe's step and beat, and the stage that beat plays in), not from file names.
5. Drop `--dry-run` to write the GIF. Add `--keyframes DIR` for one PNG per stage (and `intro.png`, `outro.png`) to look at, or to use as still evidence.

```bash
taker flow --spec flow.json -o example-flow.gif
```

![Animated flow: a token request sent, its response streamed, then the token sent to the admin API](assets/example-flow.gif)

The spec behind the GIF above is [`assets/flow.json`](assets/flow.json): synthetic data, Spanish narration, a client secret redacted with `redact` (8 characters kept readable in the image) and the bearer token with `redact_re`, a callout pinned to the scope mark, the token then sent to the admin API with a zoom on the `"role": "admin"` rows of its `200 OK`, an intro card, an outro with a verdict, and `captured_at` for the stamp. `-o example-flow.webm` writes the same flow as a WebM.

#### The spec

A JSON object. Unknown keys are refused with their path and the closest valid key. Relative paths start at the spec's directory; a spec on stdin (`--spec -`) starts at the working directory. **A spec never runs commands**: `exec`, `command`, `cmd`, `run`, `sh` or `shell` as a key or a kind is refused (exit 2). Run `taker exec` yourself and use its PNG as an `image` step, or save the session and use it as a `term` step.

| Key | Default | Meaning |
|-----|---------|---------|
| `steps` | | 1 to 8 step objects, in order (required) |
| `title` | | Text at the left of the step band. Refused if a `redact` or `redact_re` needle matches it |
| `theme` | `vscode-dark` | Theme of the band, the narration and the `snap`/`term` steps. `http` steps keep Burp's colours |
| `transition` | `fade` | `fade`, `slide` or `none` between steps. `fade` (440 ms) takes only the pixels that change through the background: the old text goes out before the new comes in, never one over the other, and what both steps share stays put. When the next step sends a redacted value the step before showed, its tagged box lifts off, flies along an arc to its place in the new step (680 ms) and waits there until its row is written around it; only the opaque box moves, never the value. Into a card (the outro), the step dims first and the card's rows come in after |
| `speed` | `1` | Playback speed, 0.25 to 4: `2` plays everything twice as fast |
| `lang` | `en` | `en` or `es`: language of the send chip (`Sending…` / `Enviando…`) and of default labels (`Step N` / `Paso N`) |
| `redact`, `redact_re` | | Literals and patterns hidden in every rendered step (`http`, `term`, `snap`) and in the narration, together with every step's own. They do not reach an `image` step's pixels: taker warns for each one (`spec redact does not apply to image step N; render it with --redact first`) |
| `hold`, `last_hold` | `0.5`, `2.5` | Seconds a settled step stays on screen after its animation and narration, and on the last step (twice `hold` when only `hold` is given) |
| `loop` | `0` | Times the GIF plays; `0` loops forever |
| `intro` | | `true` or `{"summary": "..."}`: a card before the first step with the title, a summary of up to two lines, and the stages. Needs `title` |
| `outro` | | `true` or `{"verdict": "..."}`: a card after the last step, one row per stage with its `impact` line, and the verdict in a red block under them |
| `provenance` | `true` | The outro card's muted footnote `Generated with taker <version> · <UTC>`, at the left of the stamp strip (`Generado con taker` in Spanish), the same version and time the file's metadata records; `false` leaves it out. The GIF comment, the WebM tags and each key frame's PNG text keep the version, the UTC time and the sha256 of every input either way |
| `stamp` | `capture` | The small muted line at the foot of every frame, card and key frame. `capture`: `Replay of a captured exchange` when every step is HTTP, `Replay of captured evidence` when a step is code, a terminal or an image (`Recreación de ...` in Spanish). `demo`: `Demo with made-up data` (`Demostración con datos inventados`), for training material; refused together with `captured_at` |
| `captured_at` | none | When the exchange was captured, in RFC 3339 UTC (`2026-11-27T14:03:00Z`). With it the stamp ends ` · captured 2026-11-27 14:03 UTC` (` · captura ...`), and the outro's footnote ends the same way |
| `target_s` | | Seconds one pass should stay under (1 to 600): taker warns when the video runs longer. It warns past 45 s either way |

Every step takes these keys:

| Key | Meaning |
|-----|---------|
| `kind` | `http`, `term`, `snap` or `image`. May be left out when a step has `request`/`response` (http) or a `.png` `file` (image) |
| `label` | Name in the step band (default `Step N`, counting circles) |
| `labels` | Instead of `label`, for a sent `http` step: two names, such as `["Request", "Response"]`. The step takes two circles: the band follows the request across and turns to the second in the frame the status chip shows the status, with the narration chip and the progress bar, which measures the current stage |
| `say` | Narration: a string, or a list of beats. A beat is a string or an object (`text`, `at`, `pin`, `style`, `focus`, `zoom`, `line`, `vars`; see below). A beat wraps to at most 2 lines of the narration card, or 3 of a callout; longer is refused with the advice to split it into beats |
| `impact` | What the stage showed, one line on the outro card; a list of two on a two-label step (a single line goes with the second stage) |
| `animate` | `auto` (default) or one of: `send`, `reveal`, `none` for `http`; `type`, `reveal`, `none` for `term`; `reveal`, `none` for `snap`; `none` for `image` |
| `mark`, `mark_re`, `max_marks` | As `-m`, `--mark-re` and `--max-marks` |
| `redact`, `redact_re`, `redact_keep` | As `--redact`, `--redact-re` and `--redact-keep`. A step's `redact` and `redact_re` join the spec's and hide the value in every step, its pixels, captions, titles, marks and the report; `redact_keep` applies to this step only |
| `caption` | As `-L`: the strip under the step that states what it proves |

And the keys of their own command:

| Kind | Keys | Same as |
|------|------|---------|
| `http` | `request`, `response` or `file` (a combined capture), or `har` (a HAR export) with `entry` (its index, from 0) or `match` (`{"method": "GET", "url": "<substring>"}`, exactly one entry; a selector that finds none or several lists the entries); `hr`, `hs`, `nr`, `ns`, `context`, `wrap_width`; `elapsed_ms` (the time on the status chip; it must be the measured value, such as the time the proxy recorded for the exchange, never a guess; left out, the chip shows only the status and the sending chip no count; taker warns when no chip shows it) | `taker http -r -s -f --hr --hs --nr --ns -c --wrap-width` |
| `term` | `file` (a saved transcript), `title`, `chrome`, `shadow`, `wrap_width`; `taint` and `watch` for its trace stops | `taker term` |
| `snap` | `file`, `lines`, `context`, `hl`, `lang`, `title`, `chrome`, `shadow`, `wrap_width`, `first_line`; `taint` (values a trace's `vars` draw in the marks' red) `watch` (`panel` or `inline`) and `morph`, see [Code trace](#code-trace) | `taker <file> -n -c -H --lang ...` |
| `image` | `file`: a PNG shown as it is. It takes no `mark`, `redact` or `caption`: render it with those first. `url` sets it in a browser window with that address in its bar, for a screenshot of a page: the PNG's pixels are not touched, the address is your statement of where the page was (the report gives it as the step's `url`), and one that holds a redacted value is refused | — |

A step's settled frame is the PNG its own command writes with the same keys (`taker http --flat` for an HTTP step), before GIF quantization; the tests compare them pixel for pixel. Three differences: the render's footnote (`1 region redacted`) is left out, and the band states the count instead (`1 region redacted` / `1 región redactada`), so it stays readable while the step is zoomed or dimmed; and every step sits on the background as a card with a soft shadow. A step a little shorter than the tallest (up to 40% of its own height) is grown to its height by repeating a row of its own bottom padding, so the panes end at the same place and nothing jumps between them; a much shorter one keeps its height and sits a little above the middle of the area. The canvas is as large as the largest step, so a step much smaller than it (a short terminal, a small exchange) is framed closer while it plays, up to 1.5x: the camera moves in on it, the step is scaled and never rendered again, and its key frame is still the render at its own size. A code or terminal window is a card already; an HTTP step's panes, which have no window, are inset 24 px with their corners rounded. The card's corners and shadow are chrome over the render, as the badges are. In a Spanish flow (`"lang": "es"`) an HTTP pane's chrome is in Spanish too: `Petición`/`Respuesta`, and the tabs `Legible`, `Crudo`, `Hex`, `Vista`; the `taker http` PNG stays in Burp's English.

#### Moments and beats

Each step plays as a few moments, and a beat of narration starts with one:

| Moment | When |
|--------|------|
| `request`, `response` | A two-pane `http` step: each pane as it comes in |
| `send` | The request crossing to the server, under `Sending…` |
| `reveal` | A step with one pane: `snap`, `term` with `animate: "reveal"`, a one-pane `http` |
| `marks` | The marks popping (the last pane that has marks) |
| `cmd:N` | A `term` step: the Nth `$ ` command starting to be typed (`output` for a session with no command) |
| `show` | A step that plays no animation |
| `hold` | The settled moment at the end of the step |

A beat object can also point at the evidence. Marks are lettered A, B, C, ... across the whole flow, in reading order, panes left to right, and each letter shows on its mark as a small square badge (the band's numbered circles are stages). A highlight of whole lines (`hr`, `hs`, `hl`) is context, not a mark: it takes no letter and no pin. The description cites the marks a beat points at: `(marca A)`, `(mark A)`.

| Beat key | Default | Meaning |
|----------|---------|---------|
| `text` | | What the beat says (required) |
| `at` | next moment | The moment it starts |
| `pin` | | A mark: its letter (`"B"`), or its number in the step (`2` is the step's second mark). The mark pulses, and the narration carries its badge. A beat that focuses, zooms or calls out without a pin carries the badge of every mark of the step (at most 3; past that, only the description cites them) |
| `style` | `footer` | `footer` (the narration card) or `callout` (a bubble beside the pinned mark, or beside all the marks) |
| `focus` | `false` | Dim everything but the pinned mark (or all the marks) and the lines it sits on while the beat plays: halfway toward black on a dark theme, toward the background on a light one, so the request line and host still read. A pin, a callout or a zoom dims the same way |
| `zoom` | `false` | Ease in on the pinned mark (or all the marks), up to 1.6×, and back out before the beat ends. The scale moves at an even pace for the eye (log-scale) about a fixed point, so the mark does not drift, and a sliver of the neighbouring pane is cut from the view |

| `line` | | A trace stop on that line (see [Code trace](#code-trace)): a `snap`'s source line, a `term`'s transcript line, or an `http` pane's line. `text` may then be left out or empty: a silent step |
| `pane` | | `http`, with `line`: `request` or `response`, the pane the line is numbered in; required when the step shows both |
| `speak` | | What `--voice` says for the beat instead of its text: an identifier or a symbol spelled the way it should sound. Scrubbed like the text |
| `vars` | | With `line`: the values at the stop, a list of `"name = value"` strings, shown in the watch panel beside the step |

A pin past the step's marks, a letter of another step's mark, a pin on a step whose highlights are only whole lines, or a callout on a step without marks, is refused with the beat's path.

A plain string beat starts at the next moment that opens a part of the step and has no beat yet: the request, the response, the first command, the reveal. Beats left over follow, each with a still pause of its own, before the step settles. A beat with `at` starts at that moment; one beat per moment, and a moment the step does not have is refused with the list of the ones it has. A beat stays up as long as it takes to type and read: when it needs longer than its moments last, the step waits; a beat about the request keeps the request on screen, marks up, until it is read, and only then is the request sent.

#### Code trace

![A code trace: the pointer walks the handler, the Variables panel shows each value, then the exchange and the server's log are walked line by line](assets/example-trace.gif)

```sh
taker flow --spec trace.json --scale 0.5 -o example-trace.gif
```

A `snap` step can walk the code like a debugger paused on each line. A beat with `line` is a trace stop: a yellow pointer moves to that line in the margin, the line is lit behind its text (only where the code draws nothing, so no glyph is tinted), and each line passed keeps a small dot, so the path reads at a glance. The narration chip names the line (`Paso 1 · Código · L16`) and the description starts the beat with it (`Línea 16: ...`).

```json
"taint": ["x'OR'1'='1"],
"say": [
  "We follow customerId from the request to the SQL query.",
  {"text": "customerId comes from the URL unchecked.", "line": 4, "vars": ["customerId = x'OR'1'='1"]},
  {"line": 5},
  {"text": "It is pasted into the WHERE clause.", "line": 16, "pin": "A", "zoom": true,
   "vars": ["queryString = SELECT ... WHERE customer_id = 'x'OR'1'='1' ..."]},
  {"text": "The query runs with the attacker's condition.", "line": 19}
]
```

- **Order and timing.** Stops play after the code is revealed, in the order written; `at` is refused on them. The pointer travels 170 ms plus 14 ms per row (at most 380 ms), rests 120 ms, and only then does the text start. A silent stop (`{"line": 5}`) holds at least 650 ms. The trace fades out before the step settles, so its key frame is the clean evidence.
- **Values.** `vars` show in a **Variables panel** beside the code, like a debugger's: every value the trace has shown so far, whole (wrapped over up to 4 lines), in the order they first came. The values the current stop set or changed are bright with a yellow bar, the rest muted, and the `taint` strings are in the marks' red. The panel's head names the line (`L16`). While the camera zooms, the panel stays at the right of the view and the code is framed in the room left of it. The canvas is widened when the panel needs it.
- **Inline values.** `"watch": "inline"` on the step puts each stop's values in a pill after its line instead: the last 3 stops' pills stay, faded; a long line puts its pill in the free row above or below it; a pill too wide for any room is shortened in the middle, always keeping the taint (or its start) in view (`SELECT bi… = 'x'OR'1'='1' AN… NOT NULL`). With no free room at all, the stop plays without values and taker warns.
- **Terminals and exchanges.** A `term` or `http` step takes stops too, to walk an output or a response line by line: `{"text": "The server sets no cookie flags.", "line": 4, "pane": "response"}`. Lines are numbered as the pane shows them (the transcript's lines for a terminal). The stops play once the step is all shown, after its other beats. Where there is no room beside the pane for the pointer, a yellow bar at the start of the lit line stands for it, and the chip names the pane when it is not the stage's (`Step 3 · Response · Request L3`). They take `vars` too: the panel is then headed `Values` (`Valores`) and names the pane (`Response L6`), a place for what the line does not say by itself, such as a parameter decoded (`customerId (decoded) = x'OR'1'='1`).
- **Two versions of the code.** `"morph": true` on a `snap` step walks in from the `snap` step before it by moving the lines the two share: the ones that went fade out, the new ones fade in, and the step opens with its lines in place. Use it for the code before and after a fix. It plays in the fade between the two steps (not with `transition` `slide` or `none`); every row is a row of one of the two renders, moved or blended, never redrawn.
- **With other keys.** `focus` dims all but the line; `zoom` eases in once for a run of zooming stops, pans from line to line (it keeps the view while the line stays inside it), and eases out once; `pin` must name a mark on the stop's line.
- **Example.** [`assets/trace.json`](assets/trace.json) is a whole made-up finding (`"stamp": "demo"`): it walks a synthetic handler ([`assets/cards.mjs`](assets/cards.mjs)) from the request to the query with the Variables panel, a silent stop and a zoom, then the exchange with stops on the response's lines, then the server's log in a terminal with a stop on the line that matters. `taker flow --spec assets/trace.json -o trace.mp4 --storyboard trace.png --subtitles trace.vtt` writes the video, its one-sheet summary and its captions.
- **Checks.** `line` must be a line the snap shows (else: `line 8 is not in the snap, which shows lines 1-4; widen "lines" or "context"`). Values are narration: scrubbed like it (a redacted value is its box, `<redacted S1>` in the report), checked with the beats for a secret split across them, and a name that holds a redacted value is refused. The report gives each stop's `line`, its `vars` and `vars_asserted: true`: the values are the author's statement, not read from a running program.

#### How each kind plays

| Kind | `auto` plays | Timing |
|------|--------------|--------|
| `http` with both panes | `send`: the request rows appear, the `Send` button in the request's title bar is pressed, a curved arrow runs from it into the response body under `Sending…` with a spinner (the empty pane says `Not sent yet`, then `Waiting for the response…`, in the flow's language); until the response's first beat starts, the narration keeps the request's beat, muted, so the card is never blank and, only when `elapsed_ms` is given, a millisecond count that ends on it, the chip turns into the status line, the response streams in, the marks pop | Request ≈ 0.85 s, press ≈ 0.46 s, send ≈ 1.1 s, response at most 1.7 s |
| `http` with one pane | `reveal`; a response gets the status chip as it comes in | |
| `term` | `type`: the prompt's cursor blinks once, each `$ ` command is typed behind it with a pause for Enter, its output follows | At least 30 characters/s, a command in ≈ 1.5 s |
| `snap` | `reveal`: rows appear top to bottom | |
| `image` | `none` | |

Narration is set in a proportional sans (Go Regular) on a card under the evidence, with a chip naming the stage (`Paso 2 · Respuesta`), typed at about 45 characters per second behind a caret, then held for the rest of its reading time: 290 ms per word less 0.6 of the typing (the eye reads while it types), at least 1.2 s; a step lasts as long as its animation or its narration, whichever is longer. Frames are written only when something changes, as transparent deltas on the previous frame. The intro card stays 0.7 s plus 110 ms per word of its title and summary, 1.5 to 2.5 s, its stage chips coming in 150 ms apart; with a transition, its text fades as each chip flies up into its circle of the band, which then carries the stages. On the outro the verdict comes in after the recap's rows, pulses once, and the card holds 3 s after it lands. A mark's ring plays only once the mark is on screen, never on a box still to come; a beat whose pinned mark only shows later rings not at all. The verdict is never drawn over the evidence.

#### PNG mode

Without `--spec`, `taker flow` stitches PNGs you already rendered (2 to 8), each drawn **as the PNG holds it**: not scaled, cropped or re-rendered. A step band names each step and a thin bar shows how long until the next. `--say` adds a narration band, one `--say` per image in order; the images do not animate, because a PNG has no layers to play from.

**In PNG mode, redaction happens when a step is rendered.** Hide the secret with `--redact` in the `taker http`, `term` or `exec` call that renders the step. A PNG taker did not write is accepted with a warning (`shot.png is not a taker image; its redactions were not checked by taker`), and the report shows `null` in its `taker_*` fields.

```
taker http -r request.http --redact sk_live_4xT9mK2pQrN8vW1 -o 1.png
taker term session.txt -m '"role": "admin"' -o 2.png
taker flow 1.png 2.png -s Request -s Effect --say "The client sends its secret." --say "The token lists the admins." -o poc.gif
```

A GIF frame holds at most 256 colours, so each frame gets its own palette, built from that frame's pixels, with no dithering. A step with 256 colours or fewer is exact; a typical capture has a few thousand (anti-aliased text), and on those at least 99.9% of the pixels in every hold frame are within 8 levels of the PNG per channel.

| Flag | Short | Default | Description |
|------|-------|---------|-------------|
| `--spec` | | | Play the steps a JSON spec describes; `-` reads stdin. Takes no images, `-s` or `--say` (exit 2) |
| `--example-spec` | | | Print a complete example spec and exit |
| `--spec-help` | | | Print every key a spec takes (top level and per kind), with types and defaults, and exit |
| `--say` | | | PNG mode: narration of the next image, in order. More than images, or an empty one, is refused (exit 2) |
| `--scale` | | `1` | Size of the frames written, `0.25` to `1`: `0.5` writes the flow half as wide and tall, a lighter file for a README or a chat. Frames are resampled, never drawn again. Key frames and the storyboard stay at full size |
| `--speed` | | `1` | Playback speed of a narrated flow (0.25 to 4). Overrides the spec's `speed` |
| `--title` | | | Title at the left of the band of a narrated flow. Overrides the spec's `title`, and is refused the same way when a needle matches it |
| `--step` | `-s` | `Step N` | PNG mode: label of the next step, in order; a comma is part of it. More labels than images, or an empty label, is refused (exit 2) |
| `--output` | `-o` | `output.gif`; with `--spec`, `<spec>.webm` | Output path, ending in `.gif`, `.webm` for a VP9 video, or `.mp4` for H.264 (yuv420p, faststart: the format a README, a chat or a slide deck plays; an evidence slot takes WebM). A video needs `ffmpeg` on `PATH` (exit 1 without it, with the install command and the `.gif` alternative). It must not name one of the inputs (exit 2). A WebM or `--keyframes` plays PNG mode through the narrated player. With `--spec` and no `-o`, the output is the spec's name with `.webm`, next to the spec (`flow.webm` for a spec on stdin); without `ffmpeg` it is the `.gif`, with a note that an evidence slot takes WebM |
| `--fps` | | `30` | WebM: frames per second, 10 to 60 |
| `--webm-lossless` | | | WebM: lossless VP9 in yuv444p; larger, and some browsers cannot play it. Without it: yuv420p at constant quality (CRF 20), which every browser plays |
| `--storyboard` | | | Also write every stage's key frame, and the intro and outro cards, on one sheet (`FILE.png`): the whole flow in one image, for a README or a written report. Frames are scaled down, never redrawn. The report names it under `storyboard` |
| `--voice` | | | Read the narration aloud into a `.webm` or `.mp4`: `auto` picks one of the machine's voices for the flow's language, or name one. The speech is made on the machine (`say` on macOS, `espeak-ng` elsewhere; exit 1 with the install hint when there is none), so nothing leaves it. The words are the report's narration, already scrubbed: a redacted value is said as "redacted". Each beat is held until its line is said, so a voiced flow runs longer than a silent one. A beat's `speak` gives the words to say when the written ones read badly aloud (`"speak": "customer id"` for `customerId`). The report names the engine, the voice and the clip count under `voice` |
| `--html` | | | Also write the flow as one page (`FILE.html`) that plays offline: the video, its captions and a button per chapter, all inside the file, nothing loaded from anywhere. Needs a `.webm` or `.mp4` output. The report names it under `html` |
| `--subtitles` | | | With `--spec`: also write the narration as a caption track, one cue per beat with words, timed as it plays: `FILE.vtt` (WebVTT) or `FILE.srt`. The words are the report's, already scrubbed. The report names it under `subtitles` (`path`, `cues`) |
| `--keyframes` | | | A directory: one PNG per stage of the band, named after it (`paso1-peticion.png`, `paso2-respuesta.png` in Spanish, `step1-request.png` in English), plus `intro.png` and `outro.png`. Each is a frame of the video itself, at its size: the stage's last settled frame (the evidence in full with no zoom, dimming or bubble, its last beat typed in the card), so a split step's request is kept as it was before it was sent; `beats` still lists every beat of the stage. Each has a taker PNG's metadata and a `taker:keyframe` entry (`step=1 stage=2 beats=2 at_ms=6880`, `card=intro at_ms=0`) |
| `--transition` | | `fade` | `fade` (280ms crossfade), `slide` (440ms; the next step pushes in from the right) or `none` (a cut). The band animates with the content |
| `--hold` | | 2.5 | PNG mode: seconds each step stays on screen. With `--spec`: seconds a step stays settled after its animation and narration (default 0.5; the last step 2.5). 0.2 to 60 |
| `--last-hold` | | 2× `--hold` | Seconds on the last step, where the effect is |
| `--loop` | | 0 | Times the GIF plays; `0` loops forever. Looping forever, the last step hands back to the first with the same transition; a finite loop ends on the last step |
| `--theme` | `-T` | `vscode-dark` | Colours of the step band (circles, connector, accent). Any theme, `burp` included: its orange matches a flow of HTTP captures |
| `--dry-run` | | | Build the GIF and report it, `bytes` included, without writing it |
| `--json` | | | Machine-readable report on stdout |
| `--toon` | | | Same document in TOON |

A flag typed on the command line wins over the same key in the spec. An error names where the value came from: the spec's key (`hold: must be 0.2 to 60 seconds, got 99`, `theme: unknown "nope" (valid: ...)`) or the flag (`--hold: ...`).

The GIF is written like a PNG: through a temporary file renamed into place, with the permissions a new file in that directory gets. It carries the same provenance in a GIF comment block, one `key=value` per line: `taker:version`, `taker:generated`, `taker:mode` (`flow`), `taker:command`, and one `taker:sha256:stepN` per input image, or, for a spec, `taker:sha256:spec` and one `taker:sha256:stepN:<input>` per file a step read (`request`, `response`, `transcript`, `source`, `image`). Those sums follow [Reproducing a sha256](#reproducing-a-sha256). Past 10 MB taker warns, because a GIF that size is hard to attach to a report; `--transition none` and fewer or narrower steps make it lighter. A canvas past 32000px on either side is refused (exit 4).

A WebM is encoded by `ffmpeg`, which taker starts with an argument list (never a shell) and feeds raw frames through a pipe; it writes a temporary file renamed into place, so a failed encode leaves nothing. The same provenance goes into the WebM's `comment` tag, and the title into `title`. The video is the GIF's frames sampled at `--fps`: every fade, zoom and dimming step is drawn for each sample, so motion is smoother than in the GIF. Past 20 MiB taker warns, the usual cap of an evidence upload slot. `--loop` does not apply: the player decides.

---

## Fidelity to Burp

`taker http` takes its colours from Burp Suite's own theme definition — `burp/theme/DarkTheme.json` inside the application bundle, section `colors.ui.editor.message`, where Burp names every role (`headerName`, `cookieValue`, `paramName`, `literalString`, `lineNumbers`, `gutterBorder`). Geometry (row pitch, header height, tab spacing) is measured off a real capture, and the capture is the acceptance test for both.

A structured body keeps the role colours Burp gives it: a json key comes out gold, its string value green, numbers and `true`/`false` their own colours, and the braces, colon and comma stay plain text — measured on a capture, not inferred from the role names.

Reading the palette from the source rather than from screenshot pixels is not pedantry: sampling anti-aliased text returns blends, and one earlier version of this palette carried a rule about "hex-looking" cookie values that came from reading a colour off the wrong row. Burp has a single `cookieValue` colour and it paints every cookie value with it.

Six things are deliberately **not** reproduced, because they are state or controls rather than evidence:

| Not drawn | Why |
|---|---|
| The caret's current-line band | It marks where the cursor happened to be. Drawing it would claim a cursor position in an image that has no editor behind it. |
| The scrollbar track | Same reason: it reports a scroll offset that does not exist. |
| Non-printing-character dots | They encode invisible characters the analyst never chose to show. |
| The pane drag handle | Interactive chrome; it invites a click that cannot happen. |
| The view tabs (`Pretty`, `Raw`, `Hex`) | They say nothing about the evidence, and a reader takes them for controls. The title carries a badge with the method or the status instead. |
| Burp's dense rows and flush pane | Rows have room to breathe and the pair sits in a window with a shadow, like the code and terminal shots: the palette is Burp's, the page layout is a report's. |

Burp's panels are split evenly between request and response. `taker` sizes each pane to its content instead, because the empty half of an even split is not evidence — and an even split costs enough width that the default wrap drops from 90 to about 66 columns, wrapping long cookies and bodies further.

## How it compares

taker is for one job: evidence that explains itself. Other tools are better at theirs; this is where each stands, from their own READMEs (November 2026).

| Tool | What it makes | It has, and taker does not | taker has, and it does not |
|------|---------------|----------------------------|-----------------------------|
| [VHS](https://github.com/charmbracelet/vhs) | Terminal GIF, MP4, WebM from a `.tape` script | Drives a real terminal: keys, TUIs, waiting on output, recording a live session into a tape | Code and HTTP steps, marks, narration, captions, chapters, redaction, a report with hashes |
| [webreel](https://github.com/chintan-projects/webreel) | Narrated demos of a browser, a terminal or an app | Drives a real browser (clicks, drags), several cloud and local voices, LLM script writing | Renders from files with no browser; code traced line by line; every frame cut from the same renders as the stills |
| [visual-trace](https://github.com/tlyleung/visual-trace), [vardbg](https://github.com/CCExtractor/vardbg) | A Python function's run as a video | Draws lists and dicts as cells; animates each read and write | `taker trace` reads a Python call's real lines and values too; other languages by hand; HTTP and terminal beside the code |
| [traceplay](https://github.com/feresbr1/traceplay) | An interactive step-through of an algorithm | A player you scrub step by step; arrays, graphs and trees drawn | Video and still outputs for a report; real captured exchanges |
| [mellow-lines](https://github.com/kostyniuk/mellow-lines) | Code morphing between versions | Token-level transitions (taker's `morph` moves whole lines between two versions, not tokens) | Everything above |

What taker does not do, on purpose: it never runs a command or opens a page from a spec (`taker exec` runs one command you type, outside a flow), so a flow is a replay of what you captured, not a new action against a system.

## Themes

```bash
taker --list-themes
```

| Key | Name |
|-----|------|
| `vscode-dark` *(default)* | VS Code Dark+ |
| `burp` | Burp Suite (dark) — used by `taker http`, and refused by `snap`, `exec` and `term`: its style covers the HTTP lexer's tokens, so source code would render flat. `taker flow -T burp` takes it for the step band, which has no syntax to colour |
| `dracula` | Dracula |
| `nord` | Nord |
| `catppuccin-mocha` | Catppuccin Mocha |
| `github-dark` | GitHub Dark |
| `github-light` | GitHub Light — for reports and PDFs that sit on white |
| `gruvbox` | Gruvbox |
| `one-dark` | One Dark |
| `monokai` | Monokai |
| `solarized-dark` | Solarized Dark |
| `rose-pine` | Rosé Pine |

---

## Machine-readable report (`--json` / `--toon`)

An agent or a pipeline should not have to read the messages a human reads. With
`--json`, **stdout carries one JSON document** describing the run, while stderr
keeps the human lines. `--toon` writes the same document in
[TOON](https://toonformat.dev/) — identical information, typically 25-40% fewer
tokens than the indented JSON for an agent to read. Both examples below are real
output from the `assets/` fixtures; only `output` and `version` are
generalized.

```console
$ taker --git HEAD:assets/auth.py -m cursor.execute -c 4 --toon -o auth.png
```
```
tool: taker
version: 0.3.0
mode: snap
ok: true
exit: 0
output: /abs/path/auth.png
bytes: 129485
width: 1597
height: 964
command: "taker --git HEAD:assets/auth.py -m cursor.execute -c 4 --toon -o auth.png"
generated: "2026-11-27T22:25:23Z"
source:
  kind: git
  path: assets/auth.py
  rev: 45b60c58bb68
crop:
  first: 32
  last: 63
  shown: 15
  total: 63
sha256[1]{name,sum}:
  source,2866313c2bdc57d2fbb8be45f9bb84fc909c4caf4b64e5ced6bd34fdc83cd7f3
redactions: 0
marks[1]{needle,matches,lines,kept,dropped,shown}:
  cursor.execute,2,2,2,0,2
warnings[0]:
```

Without either flag a **successful** run leaves stdout empty — the PNG is the
artifact. A **failed** run always writes a document in the TOON shape above
(`ok: false`, `exit`, `error.kind`, `error.message`), so a caller that never
passed a format flag still gets something it can classify instead of grepping
stderr prose.

```console
$ taker auth.py -m cursor.execute --redact-re 'portal-[a-z-]+' -n 10-14,32-40 --json -o auth.png
```
```json
{
  "tool": "taker",
  "version": "0.3.0",
  "mode": "snap",
  "ok": true,
  "exit": 0,
  "output": "/abs/path/auth.png",
  "bytes": 88964,
  "width": 1421,
  "height": 915,
  "command": "taker auth.py -m cursor.execute --redact-re <redacted> -n 10-14,32-40 --json -o auth.png",
  "generated": "2026-11-27T22:25:36Z",
  "source": {
    "kind": "file",
    "path": "auth.py"
  },
  "crop": {
    "first": 10,
    "last": 40,
    "shown": 14,
    "total": 63
  },
  "sha256": [
    {
      "name": "source",
      "sum": "b637103c9df602a7eaf150faaaf0dff42601e52c273b6317806340a658a3621a"
    }
  ],
  "redactions": 1,
  "marks": [
    {
      "needle": "cursor.execute",
      "matches": 2,
      "lines": 2,
      "kept": 2,
      "dropped": 0,
      "shown": 1
    }
  ],
  "warnings": [
    "marked line 62 is not in the \"auth.py\" output"
  ]
}
```

Here the second `cursor.execute` (line 62) is outside `--lines`, so `kept` is 2
but `shown` is 1, and a warning says so. The report echoes `--mark`/`--mark-re`
needles verbatim — they are instructions to circle, not secrets — while
`--redact`/`--redact-re` values are masked everywhere, including inside
`warnings[]`, `command` and an error message (even one raised before the render
started). Do not pass a mark you would not want recorded.

A run that fails says so in the same document, so a consumer never has to branch
on "did anything come out of stdout":

```json
{
  "tool": "taker",
  "version": "0.3.0",
  "mode": "snap",
  "ok": false,
  "exit": 3,
  "command": "taker nope.py --json -o x.png",
  "generated": "2026-11-27T22:25:36Z",
  "redactions": 0,
  "warnings": [],
  "error": {
    "kind": "input",
    "message": "open nope.py: no such file or directory"
  }
}
```

### Fields

The keys always come in this order, in JSON and in TOON. A key marked
*omitted* is left out when it does not apply; it is never `null` or zero.

| Key | Meaning |
| --- | --- |
| `tool`, `version`, `mode`, `ok`, `exit` | Always present. `mode` is `snap`, `http`, `exec`, `term` or `flow`. `exit` is the exit code below |
| `output`, `bytes`, `width`, `height` | The PNG (or GIF) as written, read back off disk. Omitted on a failure and on `--dry-run`, except `taker flow` reports `output` (where it would write), `bytes`, `width` and `height` on `--dry-run`: the GIF is built, only not written |
| `output_sha256`, `frames`, `duration_ms`, `transition` | `taker flow` only: the GIF file's SHA-256 (omitted on `--dry-run`), its frame count, one pass in milliseconds, and `fade`, `slide` or `none` |
| `format`, `fps`, `description`, `keyframes` | `taker flow` only: `gif` or `webm`; a WebM's frame rate; a caption for the evidence slot, at most 500 characters, one numbered part per stage (`Paso 1 Petición (POST /oauth2/token): ... Paso 2 Respuesta (200 OK): ...`, each beat under the stage it plays in; the endpoint is the method and path, without query, and is left out when a redaction touches the request line; a stage that sends a linked value adds where it came from, `valor del paso 2`), in plain ASCII separators without guillemets, ellipsis, backticks, dashes or arrows, a box spelled `[redacted S1]` with its value's tag (`[redactado S1]` in Spanish); and one row per `--keyframes` PNG: `path`, `step`, `stage`, `beats` (the stage's beats, from 1), `card` (`true` on `intro.png` and `outro.png`, with step and stage 0), `at_ms`, `redactions` |
| `steps[].resolve` | `taker flow` only, `--dry-run` included: what a step's spec resolved to, to lint a spec before rendering it. `marks`: `{letter, text, line}` per lettered mark, `text` as drawn (a box is `<redacted>`), `line` the source line it starts on. `beats`: per beat `{moment, pin, marks, style, fallback, start_ms, end_ms}`: the phase it starts with, the pinned mark (`{letter, text, line}`, omitted for none), the letters it points at, `card` or `callout` as asked, `fallback` when a callout had no room and was said in the card, and when it plays in ms from the start |
| `command`, `generated` | The invocation and its UTC time |
| `dry_run` | `true` on `--dry-run`; omitted otherwise |
| `source` | Where the bytes came from: `kind` (`file`, `git`, `stdin`, `http`, `exec`, `transcript`), `path`, and `rev` — the short commit — for `--git` |
| `crop` | The extent the image shows (`snap`, `exec`, `term`) |
| `panels` | `taker http` only: one crop per pane, `request` and `response`. A pane that was not given is omitted |
| `steps` | `taker flow` only: one row per step, `path`, `label`, `sha256` (of the PNG file, or of the step's first input), `width`, `height`, `taker_mode`, `taker_version` and `redactions` (`null` for a PNG that does not record them). A narrated flow adds `labels` (a step with two circles), `kind`, `animate`, `sources` (`name`, `path`, `sha256` per input), `narration` (scrubbed), `marks`, `start_ms` (always, `0` for the first step), `duration_ms` and `phases` (`name`, `start_ms`, `end_ms`, the `beat` that starts there, `-1` for none, and the `stage` it plays in, from 1) |
| `sha256` | One `{name, sum}` per input: `source`, `request`, `response` or `transcript`; `step1`, `step2`... for `taker flow`, or `spec` and `step1:request`, `step2:transcript`... for a spec |
| `redactions` | Always present: the black boxes the footnote declares. For `taker flow`, the sum over the steps that record a count |
| `marks` | One row per `--mark`/`--mark-re`: `needle`, `matches`, `lines`, `kept`, `dropped`, `shown` |
| `themes` | `--list-themes --json` only |
| `exec` | `taker exec` only: the command's `exit`, `timed_out` and `signal` |
| `warnings` | Always present, possibly empty |
| `help` | The next command to run; omitted when there is none |
| `error` | On a failure: `kind` and `message` |

**The fields describe what was written, not what was asked for.** `width`,
`height` and `bytes` are read back off the PNG. `crop` is the extent the image
shows, in the source's own numbering (`first`, `last`, `shown` lines, `total`),
and its `total` is `null` when the input did not start at line 1 — an excerpt's
real length is not something taker knows, and a wrong total is worse than none.
`marks` reports, per literal or pattern, over the whole input: how many matches
`--max-marks` kept (`kept`) and left out (`dropped`), and how many kept matches
sit on a line the image shows (`shown`) — a `--lines`/`--context`/`--nr`/`--ns`
trim can leave a kept match out of the view, so assert on `shown`, not `kept`,
to know a box is in the image. `command` is shell-quoted so it replays, and it
starts with the binary's base name instead of its path. `version` (and
`taker --version`) is the release tag for a release build, the module version
for `go install` or a `go build` in a git clone (a pseudo-version such as
`0.3.1-0.2026…-54baaba5771c`), `dev+<commit>` when only the commit is known,
and `dev` when nothing is. For `taker exec`, `exec` carries the child command's
outcome (`exit`, `timed_out`, and `signal` — `SIGKILL`, `SIGSEGV` — with `exit`
null when a signal ended it) — taker's own `exit` says the evidence was
produced, `exec.exit` says what the command answered. `warnings` holds the same
caveats the terminal shows — a mark that landed outside the view, a redaction
that matched nothing, a trim that cut the request line — so they survive a
consumer that never reads stderr. `--dry-run` runs the whole pipeline and
reports the same document, `crop` and `panels` included, with `dry_run: true`
and no `output`, for a preflight that never writes. `help` carries the next
command that unblocks or completes the run — widen the trim, fix the flag,
rerun without `--dry-run` — so a consumer never has to parse a manual to
recover.

`--list-themes --json` reports the palettes as data too, with `httpOnly` marking
the ones `taker snap`, `exec` and `term` refuse.

### PNG metadata

The PNG carries the same provenance as text chunks, so an image that travels
without the report still describes itself. A value that is plain ASCII is a
`tEXt` chunk; any other value (an accented caption, a non-ASCII path) is an
`iTXt` chunk, whose text is UTF-8, because `tEXt` is Latin-1 and would read
back garbled.

| Key | Value |
| --- | --- |
| `taker:version` | Same as the report's `version` |
| `taker:generated` | Same as `generated` |
| `taker:mode` | Same as `mode`: `snap`, `http`, `exec` or `term` |
| `taker:command` | Same as `command` |
| `taker:redactions` | Same as `redactions`: how many black boxes the image carries |
| `taker:sha256` | The `source` sum; `taker:sha256:request`, `taker:sha256:response` and `taker:sha256:transcript` for the other inputs |
| `taker:source` | `<kind>:<path>`, for example `file:auth.py` or `http:request.http`. Absent for stdin and `taker exec` |
| `taker:git-revision` | The short commit, for `--git` only |
| `taker:exec` | `taker exec` only: the command line as the prompt shows it |

Every `--redact` literal, its parts and every `--redact-re` match are replaced
by `<redacted>` in these chunks, as in the report, because a masked value must
not leak through provenance. The `taker:sha256*` chunks are the one exception:
they are never scrubbed. Each sum is already computed over masked text, and
scrubbing it again could only cut holes in the hex (a `--redact-re '[0-9a-f]+'`
would wipe it) and break its agreement with the report.

### Reproducing a sha256

Each `sha256` covers the input as taker matched and drew it, in every mode, not
the raw bytes. A hash of the raw bytes would let anyone who holds the image
confirm guesses at a short secret it hides. To check a sum, apply the same two
steps:

1. **Normalize.** Strip ANSI escape sequences, compose each letter that is
   followed by combining marks (NFC on that sequence only, never on a letter
   NFC would replace, such as U+212A KELVIN SIGN), then remove the BOM,
   zero-width and other invisible format characters, and the combining marks
   left over. On a line where composing would move a `--redact`,
   `--redact-re`, `--mark` or `--mark-re` match (or a `--redact` fragment) off
   its text, the sequences under that match and the shown segment next to it
   are not composed; if that is not enough, the whole line is left
   uncomposed. Those marks are then removed, so an accent there is drawn as
   its base letter.
2. **Mask.** Replace with `<redacted>`, longest match first and left to right:
   every `--redact` literal, its double-quoted form (`"value"`, quotes
   included), each of its parts between `-:=,/.;` and spaces that is 3 bytes or
   more (anywhere, even inside a longer word — stricter than the image, which
   boxes parts only as whole tokens), and every `--redact-re` match.

So `sha256sum <file>` equals the reported sum only for a plain file with
nothing redacted. For the JSON example above, the regex matches only
`portal-dev-key`:

```console
$ sed -E 's/portal-[a-z-]+/<redacted>/g' auth.py | shasum -a 256
b637103c9df602a7eaf150faaaf0dff42601e52c273b6317806340a658a3621a  -
```

For `--git` the input is the committed blob (`git cat-file blob <rev>:<path>`),
and for `taker exec` it is the transcript as drawn, the `$ ` prompt line
included (`printf '$ echo hi\nhi\n' | shasum -a 256` for `taker exec -- echo hi`).

### Exit codes

The code is part of the contract: it says what to fix without parsing a word.

| Code | `error.kind` | Meaning |
| --- | --- | --- |
| `0` | — | The PNG is on disk (or, with `--dry-run`, it would have been) |
| `1` | `output` | The evidence could not be written: encoding, disk, permissions |
| `2` | `usage` | Usage: unknown flag, bad value, a combination that cannot work, an `-o` that names the input or a directory that does not exist |
| `3` | `input` | The input cannot be used as given: unreadable, empty, a directory, no such revision, not HTTP, a `taker flow` step that is not a PNG |
| `4` | `refused` | A documented limit refused the render: past 32000px tall, nothing left to show, `taker exec` output past its cap, a `taker flow` canvas past 32000px |

Failures are reported on **both** channels: the code, the human line on stderr,
and a document on stdout carrying `error.kind`, the message and any `help`
hints — in the requested format with `--json`/`--toon` (`--json=true` counts
too), in TOON without a flag. Parse errors get the same treatment: `taker http
--bogus` exits 2 with `mode: http`, `error.kind: usage`, and `help` naming
`taker http --help` and listing that mode's flags. A failed run never writes an
image.

## Behavior

Guards against shipping a screenshot that proves nothing:

- **No matching lines** → error, exit 4 (see Exit codes). `-n 500-600` on a 100-line file will not emit a blank PNG. Same for `--nr` / `--ns`.
- **Empty input** → error, exit 3. An empty or whitespace-only file, `--git` blob or stdin, request or response, or transcript is refused instead of rendered as a blank pane.
- **Body too long to look at** → a 3000-line response renders 129 000px tall, past the 32000px cap taker keeps under what browsers decode. `taker` refuses before allocating (which would cost about a gigabyte) and names the fix — `--context` or a line range for code and HTTP, a shorter transcript for `exec` and `term`; past 8000px it warns but still renders, because that call is yours.
- **Nothing highlighted** → warning on stderr. The image is still written, but you are told the `-H` / `--hr` / `--hs` lines are not in the output.
- **`-m` matched nothing** → warning naming the literal. Shipping a screenshot whose marker silently missed is the failure this tool exists to prevent.
- **`-m` matched a lot** → the count, on stderr, every run: `--mark "abc": 25 matches on 25 lines; --max-marks keeps a mark visible`. A literal that lands on 25 lines paints a ladder of 25 boxes and looks exactly as correct as one that lands on the vulnerable line, so the count is the only thing that tells you which image you are about to publish. `--max-marks N` keeps the first N and reports the ones it left out.
- **A trimmed or excerpted view says so, in the image.** `--context`, `--lines` / `--nr` / `--ns` and `--first-line` all narrow the view, and a narrowed view that does not declare itself reads as the whole file: a reader cannot tell a 9-line response from the first 9 lines of a 3000-line one. A muted strip under the panel states it — `lines 4-12 of 87`, `12 of 87 lines` when the kept lines are not contiguous, `lines 59-63 of the excerpt` when the file's length is unknown. The strip is absent when nothing was left out.
- **Content too wide** → wraps automatically at the widest column that fits and says so, instead of cropping the line. Use `--wrap-width` to pick the width yourself.
- **A mark that falls outside the view** → warning naming the lines, because an image with one box while the note says two lines are highlighted is worse than an unmarked one. `-H 2,4 -n 1-3` says `marked line 4 is not in the "auth.py" output`; when nothing is in view the older, blunter message fires instead.
- **Skipped lines** → the gap band states the count (`··· 37 lines skipped`), so a reader can tell how much was left out.
- **Overlapping highlights** → one box. `-H 1:10-16 -m sk_live` on the same value draws the union, not nested frames that read as two findings. The `marks` counts do not change.
- **Invisible characters** → before matching, taker strips ANSI escapes, composes each letter that carries combining marks (so a decomposed `José` keeps its accent; other codepoints, such as a KELVIN SIGN homoglyph, are drawn as they are) and removes the BOM, zero-width and other format characters that would split a needle, in files, stdin, HTTP messages and transcripts alike. `--redact` and `--mark` literals get the same treatment, so a needle holding one of those characters still matches; a literal made only of them is refused (exit 2). Each step that changed something is warned (`stripped 2 ANSI escape sequences before matching`, `removed 1 invisible/format characters ...`), and the `sha256` covers the normalized text.
- **Bytes that are not UTF-8** → drawn as U+FFFD and warned with their count and first line, because the image cannot show their values.
- **An `-o` that names the input** → refused (exit 2), including a symlink to it or another spelling of its path, instead of overwriting the evidence's own source.

---

## Integration

### MCP server (AI agents)

`taker` is designed to be called by MCP servers and AI agents as part of automated security reporting pipelines. The binary is fully autonomous — no dialogs, no GUI, no network access.

```python
import subprocess

def generate_evidence(file_path: str, highlight_lines: str, context: int = 5, output: str = "evidence.png") -> str:
    result = subprocess.run([
        "taker", file_path,
        "--highlight", highlight_lines,
        "--context", str(context),
        "--output", output,
    ], capture_output=True, text=True)
    if result.returncode != 0:
        raise RuntimeError(result.stderr)
    return output
```

### SAST pipeline

```yaml
# GitHub Actions example
- name: Generate vulnerability evidence
  run: |
    taker src/auth/login.py \
      --highlight "${{ env.VULN_LINE }}" \
      --context 5 \
      --theme github-dark \
      --output evidence/${{ env.FINDING_ID }}.png
```

### Fluid Attacks MCP integration

`taker` is the evidence generation backend for the [fluid-mcp](https://github.com/cvargas/fluid-mcp) server. The `generate_code_evidence` tool calls `taker` to produce screenshot evidence that is then uploaded to Fluid Attacks Integrates via GraphQL.

---

## How it works

```
Source file
    │
    ▼
highlight.Tokenize()          ← chroma lexer (200+ languages)
    │  syntax tokens with RGB colors
    ▼
highlight.FilterLines()       ← apply --lines spec, insert gap sentinels
    │
    ▼
render.buildVisualLines()     ← apply word wrap if --wrap
    │
    ▼
render.Render()               ← 4-pass image composition
    │   Pass 1: fill backgrounds (editor, tab bar, gutter)
    │   Pass 2: draw header (tab bar or HTTP panel header)
    │   Pass 3: draw visual lines (line numbers, tokens, highlights)
    │   Pass 4: draw highlight border
    ▼
png.Encode()                  ← output PNG at 144 DPI (2× retina quality)
```

For HTTP mode, `RenderHTTP()` runs two parallel render passes and composites the panels side by side with a vertical divider.

---

## Supported languages

Any language supported by [chroma](https://github.com/alecthomas/chroma) — 200+ lexers including Go, Python, JavaScript, TypeScript, Java, Rust, PHP, Ruby, C/C++, C#, YAML, JSON, SQL, Bash, HCL/Terraform, XML, HTML, and HTTP.

Language is auto-detected from the file extension (for `--git`, from the path in the revision). Override with `--lang`:

```bash
taker payload.txt --lang sql -H 3 -o evidence.png
```

A `--lang` that names no lexer is not an error, but it is warned, with the
language used instead (`--lang "pyhton" is not a language taker knows;
highlighted as plain text instead`). Bytes that are not UTF-8 draw as U+FFFD;
the run warns with their count and the first line that holds one (for `taker
http`, only in the start line and headers — the body has its own binary-body
warning).

---

## File type icons

Icons are rendered using [Symbols Nerd Font](https://www.nerdfonts.com/) embedded in the binary. Supported file types with distinct icons:

`.go` `.py` `.js` `.ts` `.tsx` `.jsx` `.rs` `.java` `.rb` `.php` `.cs` `.c` `.cpp` `.h` `.html` `.css` `.scss` `.yaml` `.yml` `.md` `.sh` `.sql` `.tf` `.hcl` `.xml`

---

## Dependencies

| Package | Purpose |
|---------|---------|
| [alecthomas/chroma](https://github.com/alecthomas/chroma) | Syntax highlighting (200+ languages) |
| [alecthomas/kong](https://github.com/alecthomas/kong) | CLI flag parsing |
| [golang.org/x/image](https://pkg.go.dev/golang.org/x/image) | Font rendering, image primitives |
| [golang.org/x/text](https://pkg.go.dev/golang.org/x/text) | NFC composition of input text |

**Embedded assets:**
- [JetBrains Mono](https://www.jetbrains.com/lp/mono/) — code font (SIL Open Font License 1.1)
- [Symbols Nerd Font](https://www.nerdfonts.com/) — file type icons (MIT License)

---

## License

MIT — see [LICENSE](LICENSE).

Third-party licenses:
- **JetBrains Mono**: [SIL Open Font License 1.1](https://scripts.sil.org/OFL)
- **Symbols Nerd Font**: [MIT License](https://github.com/ryanoasis/nerd-fonts/blob/master/LICENSE)
- **chroma**: [MIT License](https://github.com/alecthomas/chroma/blob/master/COPYING)
- **kong**: [MIT License](https://github.com/alecthomas/kong/blob/master/LICENSE)
