package main

import (
	"encoding/base64"
	"fmt"
	"html"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Chapters are a flow's steps as a player's chapter list: a viewer jumps
// to the request, the code or the effect without scrubbing. The titles are
// the band's labels, already checked against the spec's needles.

// Chapter is one step's place in a pass of the flow.
type Chapter struct {
	Title   string `json:"title"`
	StartMS int    `json:"start_ms"`
	EndMS   int    `json:"end_ms"`
}

// flowChapters is one chapter per step, from the first frame to the last:
// a step's chapter runs to the next step's start, so the cards and the
// transitions around a step belong to it.
func flowChapters(steps []FlowStep, durationMS int) []Chapter {
	var out []Chapter
	for _, st := range steps {
		if st.StartMS == nil {
			continue
		}
		title := st.Label
		if len(st.Labels) > 0 {
			title = strings.Join(st.Labels, " → ")
		}
		if title == "" {
			title = fmt.Sprintf("%d", len(out)+1)
		}
		out = append(out, Chapter{Title: title, StartMS: *st.StartMS})
	}
	for i := range out {
		out[i].EndMS = durationMS
		if i+1 < len(out) {
			out[i].EndMS = out[i+1].StartMS
		}
	}
	if len(out) > 0 {
		out[0].StartMS = 0
	}
	return out
}

// ffmetadata is the chapters in ffmpeg's metadata format.
func ffmetadata(chapters []Chapter) string {
	esc := strings.NewReplacer(`\`, `\\`, "=", `\=`, ";", `\;`, "#", `\#`, "\n", " ")
	var b strings.Builder
	b.WriteString(";FFMETADATA1\n")
	for _, c := range chapters {
		fmt.Fprintf(&b, "[CHAPTER]\nTIMEBASE=1/1000\nSTART=%d\nEND=%d\ntitle=%s\n", c.StartMS, c.EndMS, esc.Replace(c.Title))
	}
	return b.String()
}

// muxChapters writes the chapters into the video at path: a copy of its
// streams with the chapter list added, swapped in for the file. The
// pictures are not encoded again.
func muxChapters(path string, chapters []Chapter) error {
	if len(chapters) < 2 {
		return nil // one chapter says nothing a player's bar does not
	}
	bin, err := exec.LookPath("ffmpeg")
	if err != nil {
		return errNoFFmpeg
	}
	dir := filepath.Dir(path)
	meta, err := os.CreateTemp(dir, ".taker-chapters-*.txt")
	if err != nil {
		return err
	}
	defer os.Remove(meta.Name())
	if _, err := meta.WriteString(ffmetadata(chapters)); err != nil {
		meta.Close()
		return err
	}
	meta.Close()
	tmp := filepath.Join(dir, ".taker-chapters-"+filepath.Base(path))
	defer os.Remove(tmp)
	args := []string{"-hide_banner", "-loglevel", "error", "-nostats", "-i", path, "-f", "ffmetadata", "-i", meta.Name(),
		"-map", "0", "-map_metadata", "0", "-map_chapters", "1", "-c", "copy"}
	if isMP4(path) {
		args = append(args, "-movflags", "+faststart")
	}
	args = append(args, "-y", tmp)
	if out, err := exec.Command(bin, args...).CombinedOutput(); err != nil {
		return fmt.Errorf("ffmpeg (chapters): %s", strings.TrimSpace(string(out)))
	}
	return os.Rename(tmp, path)
}

// htmlPage is the flow as one page that plays offline: the video, its
// captions and its chapters, with nothing loaded from anywhere.
func htmlPage(title, description, mime string, video []byte, vtt string, chapters []Chapter, foot string) string {
	var b strings.Builder
	e := html.EscapeString
	if title == "" {
		title = "taker flow"
	}
	fmt.Fprintf(&b, `<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>%s</title>
`, e(title))
	b.WriteString(`<style>
:root{color-scheme:dark;--bg:#0b0d12;--panel:#131720;--panel2:#171d29;--line:#232a38;--text:#e8edf7;--muted:#98a3b7;--accent:#3b82f6;--accent2:#0b63c5;--soft:rgba(59,130,246,.16)}
*{box-sizing:border-box}
body{margin:0;background:radial-gradient(circle at 50% -10%,#162033 0,#0b0d12 42rem);color:var(--text);font:15px/1.5 system-ui,-apple-system,"Segoe UI",sans-serif;font-variant-numeric:tabular-nums}
main{max-width:1480px;margin:0 auto;padding:28px 22px 34px}
.top{display:flex;align-items:end;justify-content:space-between;gap:18px;margin-bottom:18px}
h1{font-size:clamp(22px,3vw,34px);line-height:1.15;font-weight:680;letter-spacing:-.025em;margin:0}
.eyebrow{margin:5px 0 0;color:var(--muted);font-size:12px;text-transform:uppercase;letter-spacing:.14em}
.badge{flex:none;color:#bfd3ff;background:var(--soft);border:1px solid rgba(59,130,246,.34);border-radius:999px;padding:6px 12px;font-size:13px;white-space:nowrap}
.stage{display:block}
.stage.has-transcript{display:grid;grid-template-columns:minmax(0,1fr);gap:18px;align-items:start}
.screen,.transcript-card,.desc-card{background:linear-gradient(180deg,var(--panel2),var(--panel));border:1px solid var(--line);border-radius:18px;box-shadow:0 18px 55px rgba(0,0,0,.34)}
.screen{padding:14px}
.video-frame{position:relative;border-radius:14px;padding:1px;background:linear-gradient(180deg,#35415a,#151a25);box-shadow:0 0 0 1px rgba(255,255,255,.02),0 16px 48px rgba(0,0,0,.42),0 0 34px rgba(59,130,246,.08)}
video{width:100%;height:auto;border-radius:13px;background:#000;display:block}
video::cue{background:rgba(7,10,16,.78);color:#fff;text-shadow:0 1px 2px #000;font-family:system-ui,-apple-system,"Segoe UI",sans-serif}
nav{display:flex;gap:3px;margin:14px 0 0;padding:3px;background:#0d1119;border:1px solid var(--line);border-radius:12px;min-height:48px}
nav button{position:relative;flex:1 1 0;min-width:0;overflow:hidden;font: inherit;color:#d8e0ef;background:transparent;border:0;border-radius:9px;padding:9px 10px 12px;text-align:left;cursor:pointer;white-space:nowrap;text-overflow:ellipsis;transition:background .15s,color .15s}
nav button small{opacity:.66;margin-left:7px;font-size:11px}
nav button::after{content:"";position:absolute;left:0;bottom:0;height:3px;width:var(--fill,0%);background:linear-gradient(90deg,var(--accent2),var(--accent));box-shadow:0 0 10px rgba(59,130,246,.6)}
nav button:hover{background:#1a2231}
nav button.on{color:#fff;background:linear-gradient(180deg,rgba(59,130,246,.22),rgba(59,130,246,.08))}
.transport{display:flex;align-items:center;flex-wrap:wrap;gap:8px;margin-top:12px;padding:10px;background:#0d1119;border:1px solid var(--line);border-radius:12px}
.transport button,.copybtn{font:inherit;color:#dbe4f2;background:#1a2130;border:1px solid #2c3649;border-radius:999px;padding:6px 12px;cursor:pointer}
.transport button:hover,.copybtn:hover{border-color:var(--accent);color:#fff}
.transport button.on,.speeds button.on{color:#fff;background:var(--accent2);border-color:var(--accent2)}
#play{min-width:76px;color:#fff;background:var(--accent2);border-color:var(--accent2)}
.time{color:#c8d1e2;min-width:106px;text-align:center;font-weight:590}
.speeds{display:flex;gap:4px;padding:2px;background:#101521;border:1px solid #202839;border-radius:999px}
.speeds button{padding:4px 9px;border-color:transparent;background:transparent;font-size:13px}
.transport .spacer{flex:1}
.desc-card{display:flex;align-items:start;justify-content:space-between;gap:16px;margin-top:14px;padding:14px 16px}
.desc-card p{margin:0;color:#bdc7d8;flex:1}
.copybtn{flex:none;font-size:13px}
.copybtn.done{color:#8ee6b0;border-color:#2c7a4b}
.transcript-card{overflow:hidden;display:flex;flex-direction:column;max-height:760px}
.transcript-card h2{font-size:13px;font-weight:650;color:#aeb9ce;letter-spacing:.11em;text-transform:uppercase;margin:0;padding:13px 15px;border-bottom:1px solid var(--line)}
#transcript{overflow-y:auto;overscroll-behavior:contain;padding:7px;scrollbar-color:#34405a transparent}
.cue{display:grid;grid-template-columns:48px 1fr;gap:10px;width:100%;padding:9px 10px;border:0;border-radius:10px;background:transparent;color:#c6cfdf;text-align:left;font:inherit;cursor:pointer}
.cue time{color:#74839e;font-size:12px;padding-top:2px}
.cue:hover{background:#1a2231}
.cue.on{background:linear-gradient(90deg,rgba(59,130,246,.22),rgba(59,130,246,.06));color:#fff;box-shadow:inset 2px 0 0 var(--accent)}
.cue.on time{color:#a9c6ff}
footer{color:#7f8aa0;font-size:12px;margin-top:18px;text-align:center}
.keys{color:#687389;font-size:11px;text-align:center;margin-top:5px}
@media (min-width:1080px){.stage.has-transcript{grid-template-columns:minmax(0,7fr) minmax(280px,3fr)}.transcript-card{position:sticky;top:18px;max-height:calc(100vh - 36px)}}
@media (max-width:760px){main{padding:18px 10px 24px}.top{align-items:start;flex-direction:column}.screen{padding:9px}.transport{gap:6px}.time{order:-1;width:100%}.desc-card{flex-direction:column}.cue{grid-template-columns:43px 1fr}}
</style></head><body><main>
`)
	fmt.Fprintf(&b, `<header class="top"><div><h1>%s</h1><p class="eyebrow">Offline flow replay</p></div><span id="stagebadge" class="badge">0:00 / 0:00</span></header>
`, e(title))
	stageClass := "stage"
	if vtt != "" {
		stageClass += " has-transcript"
	}
	fmt.Fprintf(&b, `<div id="theater" class="%s">
<section class="screen" id="screen"><div class="video-frame">
`, stageClass)
	fmt.Fprintf(&b, `<video id="v" controls playsinline src="data:%s;base64,%s">`, mime, base64.StdEncoding.EncodeToString(video))
	if vtt != "" {
		fmt.Fprintf(&b, `<track default kind="captions" srclang="und" label="Narration" src="data:text/vtt;base64,%s">`,
			base64.StdEncoding.EncodeToString([]byte(vtt)))
	}
	b.WriteString("</video></div>\n")
	if len(chapters) > 1 {
		b.WriteString("<nav>")
		for i, c := range chapters {
			fmt.Fprintf(&b, `<button data-t="%.3f" data-e="%.3f">%d. %s<small>%d:%02d</small></button>`,
				float64(c.StartMS)/1000, float64(c.EndMS)/1000, i+1, e(c.Title), c.StartMS/60000, c.StartMS/1000%60)
		}
		b.WriteString("</nav>\n")
	}
	b.WriteString(`<div class="transport"><button id="play" type="button">Play</button><span class="time" id="time">0:00 / 0:00</span><div class="speeds" role="group" aria-label="Playback speed"><button type="button" data-speed="0.5">0.5×</button><button type="button" data-speed="0.75">0.75×</button><button type="button" data-speed="1" class="on">1×</button><button type="button" data-speed="1.25">1.25×</button><button type="button" data-speed="1.5">1.5×</button><button type="button" data-speed="2">2×</button></div><button id="loop" type="button">Loop</button>`)
	if vtt != "" {
		b.WriteString(`<button id="caps" type="button">Captions</button>`)
	}
	b.WriteString(`<span class="spacer"></span><button id="full" type="button">Fullscreen</button></div>
`)
	if description != "" {
		fmt.Fprintf(&b, `<section class="desc-card"><p id="desc">%s</p><button class="copybtn" id="copy" type="button">Copy</button></section>
`, e(description))
	}
	b.WriteString("</section>\n")
	if vtt != "" {
		b.WriteString(`<aside class="transcript-card"><h2>Transcript</h2><div id="transcript"></div></aside>
`)
	}
	b.WriteString("</div>\n")
	if foot != "" {
		fmt.Fprintf(&b, "<footer>%s</footer>\n", e(foot))
	}
	b.WriteString(`<div class="keys">Space/K play · ←/→ seek ±2s · J/L chapter · C captions · F fullscreen</div>
</main><script>
const v=document.getElementById('v'),bs=[...document.querySelectorAll('nav button')],timeEl=document.getElementById('time'),badge=document.getElementById('stagebadge');
const playBtn=document.getElementById('play'),loopBtn=document.getElementById('loop'),fullBtn=document.getElementById('full'),capBtn=document.getElementById('caps'),trackEl=v.querySelector('track');
function fmt(t){if(!isFinite(t)||t<0)t=0;t=Math.floor(t);return Math.floor(t/60)+':'+String(t%60).padStart(2,'0')}
function chapterIndex(){const t=v.currentTime,i=bs.findIndex(b=>t>=+b.dataset.t&&t<+b.dataset.e);return i<0&&bs.length&&t>=+bs[bs.length-1].dataset.t?bs.length-1:i}
const chapterNames=bs.map(b=>b.childNodes.length?b.childNodes[0].textContent.trim():'');
bs.forEach((b,i)=>{const st=+b.dataset.t,en=+b.dataset.e;b.style.flexGrow=Math.max(1,en-st);b.title=chapterNames[i]+' ('+fmt(st)+'–'+fmt(en)+')';b.onclick=ev=>{const r=b.getBoundingClientRect(),f=Math.min(.999,Math.max(0,(ev.clientX-r.left)/Math.max(1,r.width)));v.currentTime=st+(en-st)*f;v.play()}});
function updateTransport(){playBtn.textContent=v.paused?'Play':'Pause';loopBtn.classList.toggle('on',v.loop)}
let cueRows=[],cues=[],activeCue=-1;
function unescapeCue(s){return s.replace(/&lt;/g,'<').replace(/&gt;/g,'>').replace(/&quot;/g,'"').replace(/&#39;/g,"'").replace(/&amp;/g,'&')}
function parseVTT(src){const out=[],lines=src.replace(/\r/g,'').split('\n'),re=/^(\d\d):(\d\d):(\d\d)\.(\d\d\d)\s+-->\s+(\d\d):(\d\d):(\d\d)\.(\d\d\d)/;for(let i=0;i<lines.length;i++){const m=lines[i].match(re);if(!m)continue;const t=(+m[1])*3600+(+m[2])*60+(+m[3])+(+m[4])/1000,end=(+m[5])*3600+(+m[6])*60+(+m[7])+(+m[8])/1000,text=[];for(i++;i<lines.length&&lines[i].trim()!=='';i++)text.push(lines[i]);out.push({t:t,end:end,text:text.join(' ')})}return out}
const transcript=document.getElementById('transcript');
if(trackEl&&transcript){try{const raw=trackEl.getAttribute('src'),b64=raw.slice(raw.indexOf(',')+1),bin=atob(b64),bytes=Uint8Array.from(bin,c=>c.charCodeAt(0)),text=new TextDecoder('utf-8').decode(bytes);cues=parseVTT(text);cues.forEach((cue,i)=>{const row=document.createElement('button');row.type='button';row.className='cue';row.dataset.t=cue.t;const tm=document.createElement('time');tm.textContent=fmt(cue.t);const tx=document.createElement('span');tx.textContent=unescapeCue(cue.text);row.append(tm,tx);row.onclick=()=>{v.currentTime=cue.t+.01;v.play()};transcript.appendChild(row);cueRows.push(row)})}catch(err){transcript.textContent=''}}
function updateCues(){if(!cues.length)return;const t=v.currentTime,idx=cues.findIndex(c=>t>=c.t&&t<c.end);if(idx===activeCue)return;activeCue=idx;cueRows.forEach((r,i)=>r.classList.toggle('on',i===idx));if(idx>=0){const r=cueRows[idx],top=r.offsetTop-transcript.clientHeight/2+r.clientHeight/2;transcript.scrollTo({top:top,behavior:'smooth'})}}
function update(){const total=v.duration||0,now=v.currentTime||0,idx=chapterIndex();timeEl.textContent=fmt(now)+' / '+fmt(total);bs.forEach((b,i)=>{const st=+b.dataset.t,en=+b.dataset.e;let fill=0;if(i<idx)fill=100;else if(i===idx)fill=Math.max(0,Math.min(100,(now-st)/Math.max(.001,en-st)*100));b.style.setProperty('--fill',fill+'%');b.classList.toggle('on',i===idx)});badge.textContent=(idx>=0?chapterNames[idx]+' · ':'')+fmt(now)+' / '+fmt(total);updateCues();updateTransport()}
function togglePlay(){if(v.paused)v.play();else v.pause()}
let capUser=false;
function toggleCaptions(){if(!trackEl)return;capUser=true;const tr=trackEl.track;tr.mode=tr.mode==='showing'?'hidden':'showing';if(capBtn)capBtn.classList.toggle('on',tr.mode==='showing')}
function fullscreen(){const el=document.getElementById('screen');if(document.fullscreenElement)document.exitFullscreen();else if(el.requestFullscreen)el.requestFullscreen();else if(v.webkitEnterFullscreen)v.webkitEnterFullscreen()}
function jumpChapter(d){if(!bs.length)return;let i=chapterIndex();if(i<0)i=d>0?-1:0;i=Math.max(0,Math.min(bs.length-1,i+d));v.currentTime=+bs[i].dataset.t;v.play()}
playBtn.onclick=togglePlay;loopBtn.onclick=()=>{v.loop=!v.loop;updateTransport()};fullBtn.onclick=fullscreen;if(capBtn)capBtn.onclick=toggleCaptions;
document.querySelectorAll('.speeds button').forEach(b=>b.onclick=()=>{v.playbackRate=+b.dataset.speed;document.querySelectorAll('.speeds button').forEach(x=>x.classList.toggle('on',x===b))});
function hideDefaultCaps(){if(trackEl&&!capUser){trackEl.track.mode='hidden';if(capBtn)capBtn.classList.remove('on')}}
hideDefaultCaps();
const copyBtn=document.getElementById('copy'),desc=document.getElementById('desc');
if(copyBtn&&desc)copyBtn.onclick=async()=>{let ok=false;try{await navigator.clipboard.writeText(desc.textContent);ok=true}catch(e){}if(!ok){const ta=document.createElement('textarea');ta.value=desc.textContent;ta.style.position='fixed';ta.style.opacity='0';document.body.appendChild(ta);ta.select();try{document.execCommand('copy')}catch(e){}ta.remove()}copyBtn.textContent='Copied';copyBtn.classList.add('done');setTimeout(()=>{copyBtn.textContent='Copy';copyBtn.classList.remove('done')},1100)};
document.addEventListener('keydown',e=>{if(e.ctrlKey||e.metaKey||e.altKey||e.shiftKey)return;const tag=e.target&&e.target.tagName;if(tag==='INPUT'||tag==='TEXTAREA'||tag==='SELECT')return;const key=e.key===' '?' ':e.key.toLowerCase();if(key===' '||key==='k'){e.preventDefault();togglePlay()}else if(key==='arrowleft'){e.preventDefault();v.currentTime=Math.max(0,v.currentTime-2)}else if(key==='arrowright'){e.preventDefault();v.currentTime=Math.min(v.duration||Infinity,v.currentTime+2)}else if(key==='j'){e.preventDefault();jumpChapter(-1)}else if(key==='l'){e.preventDefault();jumpChapter(1)}else if(key==='c'){e.preventDefault();toggleCaptions()}else if(key==='f'){e.preventDefault();fullscreen()}});
v.ontimeupdate=update;v.onloadedmetadata=()=>{hideDefaultCaps();update()};v.ondurationchange=update;v.onplay=updateTransport;v.onpause=updateTransport;update();
</script></body></html>
`)
	return b.String()
}

// writeHTML writes the flow's page beside it.
func writeHTML(path, video string, rep *reporter, title string, chapters []Chapter) error {
	data, err := os.ReadFile(video)
	if err != nil {
		return err
	}
	mime := "video/webm"
	if isMP4(video) {
		mime = "video/mp4"
	}
	vtt := ""
	if cues := flowCues(rep.rep.Steps); len(cues) > 0 {
		vtt = renderSubs(cues, false)
	}
	foot := "taker " + version + " · " + footDate(rep.rep.Generated)
	page := htmlPage(title, rep.rep.Description, mime, data, vtt, chapters, foot)
	return writeOutputFile(path, ".html", rep, func(tmp string) error { return os.WriteFile(tmp, []byte(page), 0o644) })
}
