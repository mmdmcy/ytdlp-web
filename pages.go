package main

import (
	_ "embed"
	"strings"
)

// The pages, byte for byte as the Rust service rendered them, with
// accessibility, error recovery, and contrast fixes.

//go:embed page.css
var pageCSS string

const appName = "YTDLP Web"

var htmlEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;")

func htmlEscape(value string) string { return htmlEscaper.Replace(value) }

func page(title, body string) string {
	return `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1, viewport-fit=cover, interactive-widget=resizes-content">
<title>` + htmlEscape(title) + `</title>
<style>
` + pageCSS + `
</style>
</head>
<body>` + body + `</body>
</html>`
}

// loginBody shows the organization login when OIDC is set and the password
// form when a local password is set.
func loginBody(oidcEnabled, localEnabled bool, message string) string {
	return loginPageBody(oidcEnabled, localEnabled, false, message)
}

func loginPageBody(oidcEnabled, localEnabled, loggedOut bool, message string) string {
	notice := ""
	if loggedOut {
		notice = `<p>You have been logged out.</p>`
	}
	organization := ""
	if oidcEnabled {
		label := "Organization login"
		if loggedOut {
			label = "Sign in again"
		}
		organization = `<a class="button" href="/auth/oidc/start">` + label + `</a>`
		if localEnabled {
			organization += `
  <p>Or use the local break-glass account:</p>`
		}
	}
	errorHTML := ""
	if message != "" {
		errorHTML = `<p class="error" role="alert">` + message + `</p>`
	}
	form := ""
	if localEnabled {
		form = `<form action="/login" method="post">
    <label for="password">Local password</label>
    <input id="password" name="password" type="password" autocomplete="current-password" autofocus required>
    <button type="submit">Local login</button>
  </form>`
	}
	if notice != "" {
		return `
<main class="login">
  <h1>` + appName + `</h1>
  ` + notice + `
  ` + organization + `
  ` + errorHTML + `
  ` + form + `
</main>
`
	}
	return `
<main class="login">
  <h1>` + appName + `</h1>
  ` + organization + `
  ` + errorHTML + `
  ` + form + `
</main>
`
}

func authErrorBody(message string, localEnabled bool) string {
	href := "/login?error=1"
	back := "Back to login"
	if localEnabled {
		href = "/login"
		back = "Use local break-glass login"
	}
	return `<main class="login"><h1>` + appName + `</h1><p class="error" role="alert">` + message +
		`</p><p><a class="button ghost" href="` + href + `">` + back + `</a></p></main>`
}

func downloadsPage(jobs []job) string {
	return downloadsPageWithState(jobs, "", "")
}

func downloadsPageWithState(jobs []job, rawURL, errMsg string) string {
	var list strings.Builder
	for i, j := range jobs {
		if i == 12 {
			break
		}
		label := j.Status
		if j.Filename != nil {
			label = *j.Filename
		}
		list.WriteString(`<a class="job" href="/downloads/jobs/` + htmlEscape(j.ID) + `"><strong>` + htmlEscape(label) + `</strong><span>` + htmlEscape(j.Progress) + `</span></a>`)
	}
	errorHTML := ""
	inputAttrs := ""
	if errMsg != "" {
		errorHTML = `<p id="url-error" class="error" role="alert">` + htmlEscape(errMsg) + `</p>`
		inputAttrs = ` aria-invalid="true" aria-describedby="url-error"`
	}
	valueAttr := ""
	if rawURL != "" {
		valueAttr = ` value="` + htmlEscape(rawURL) + `"`
	}
	return page(appName, `
<nav><a class="brand" href="/">`+appName+`</a><form action="/logout" method="post"><button class="ghost" type="submit">Log out</button></form></nav>
<main class="download">
  <h1>`+appName+`</h1>
  `+errorHTML+`
  <form action="/downloads" method="post" class="download-form">
    <label for="youtube-url">YouTube URL</label>
    <input id="youtube-url" name="url" type="text" inputmode="url" placeholder="https://youtu.be/..."`+valueAttr+inputAttrs+` required autofocus>
    <button type="submit">Download Video</button>
  </form>
  <section class="jobs" aria-label="Recent downloads">`+list.String()+`</section>
</main>
`)
}

func jobPage(id string) string {
	escaped := htmlEscape(id)
	return page(appName, `
<nav><a class="brand" href="/">`+appName+`</a><a class="nav-link" href="/downloads">Downloads</a></nav>
<main class="download">
  <h1 id="state" role="status" aria-live="polite">Preparing</h1>
  <div class="bar"><div id="fill"></div></div>
  <p id="error" class="error" role="alert" hidden></p>
  <div id="actions" class="actions" hidden>
    <button type="button" id="retry" hidden>Retry</button>
    <a class="button" id="signin" href="/login" hidden>Sign in</a>
    <a class="button ghost" id="back" href="/" hidden>Back to downloads</a>
  </div>
  <p id="ready" hidden><a class="button" id="file" href="/downloads/jobs/`+escaped+`/file">Save</a></p>
  <pre id="log"></pre>
</main>
<script>
const statusUrl = "/downloads/jobs/`+escaped+`/status";
const stateEl = document.getElementById("state");
const fillEl = document.getElementById("fill");
const logEl = document.getElementById("log");
const errorEl = document.getElementById("error");
const readyEl = document.getElementById("ready");
const actionsEl = document.getElementById("actions");
const retryBtn = document.getElementById("retry");
const signinLink = document.getElementById("signin");
const backLink = document.getElementById("back");
const maxRetries = 4;
let attempts = 0;
let pollTimer = null;

function width(progress) {
  const match = String(progress || "").match(/([0-9.]+)%/);
  if (!match) return "8%";
  return Math.max(4, Math.min(100, Number(match[1]))) + "%";
}

function showError(message, options) {
  const opts = options || {};
  errorEl.textContent = message;
  errorEl.hidden = false;
  retryBtn.hidden = !opts.retry;
  signinLink.hidden = !opts.signin;
  backLink.hidden = !opts.back;
  actionsEl.hidden = !(opts.retry || opts.signin || opts.back);
}

function clearError() {
  errorEl.textContent = "";
  errorEl.hidden = true;
  retryBtn.hidden = true;
  signinLink.hidden = true;
  backLink.hidden = true;
  actionsEl.hidden = true;
}

function schedulePoll(delayMs) {
  if (pollTimer !== null) clearTimeout(pollTimer);
  pollTimer = setTimeout(() => {
    pollTimer = null;
    poll();
  }, delayMs);
}

async function poll() {
  try {
    const response = await fetch(statusUrl, {cache: "no-store"});
    if (response.status === 401) {
      stateEl.textContent = "Session expired";
      showError("Your session expired. Sign in again to check this download.", {signin: true});
      return;
    }
    if (response.status === 404) {
      stateEl.textContent = "Job not found";
      showError("This download job has expired or no longer exists.", {back: true});
      return;
    }
    if (!response.ok) {
      throw new Error("HTTP " + response.status);
    }
    let job;
    try {
      job = await response.json();
    } catch (_) {
      throw new Error("Invalid status response");
    }
    if (!job || typeof job !== "object" || typeof job.status !== "string") {
      throw new Error("Invalid status response");
    }
    attempts = 0;
    clearError();
    stateEl.textContent = job.status + (job.progress ? " · " + job.progress : "");
    fillEl.style.width = width(job.progress);
    logEl.textContent = Array.isArray(job.log) ? job.log.join("\n") : "";
    if (job.status === "error") {
      showError(job.error || "Download failed.", {back: true});
      return;
    }
    if (job.status === "complete") {
      readyEl.hidden = false;
      fillEl.style.width = "100%";
      return;
    }
    schedulePoll(1500);
  } catch (_) {
    attempts += 1;
    if (attempts <= maxRetries) {
      showError("Connection interrupted. Retrying (" + attempts + "/" + maxRetries + ")...", {retry: true});
      schedulePoll(Math.min(1500 * attempts, 6000));
      return;
    }
    stateEl.textContent = "Status unavailable";
    showError("Could not reach the server to check download status.", {retry: true, back: true});
  }
}

retryBtn.addEventListener("click", () => {
  if (pollTimer !== null) {
    clearTimeout(pollTimer);
    pollTimer = null;
  }
  attempts = 0;
  clearError();
  stateEl.textContent = "Checking status";
  poll();
});

poll();
</script>
`)
}
