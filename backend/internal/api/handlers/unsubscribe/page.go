package unsubscribe

import (
	"bytes"
	"html/template"
	"net/http"

	"psychic-homily-backend/internal/logger"
	"psychic-homily-backend/internal/respond"
)

// browserConfirmField is the hidden field the confirm page's form carries. It
// marks a POST as a person in a browser, who gets a page, where every other
// POST is a machine and gets JSON.
const browserConfirmField = "ph_confirm"

// pageCSP replaces the API-wide policy, which forbids the pages' inline styles
// and makes a browser refuse to submit the confirm form. Nothing is loaded, no
// script runs, and the form can only post back to this origin.
const pageCSP = "default-src 'none'; style-src 'unsafe-inline'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'"

// wantsPage reports whether the answer is read by a person in a browser.
func wantsPage(r *http.Request) bool {
	return r.Method != http.MethodPost || r.PostFormValue(browserConfirmField) != ""
}

// page is the data of the one layout all unsubscribe pages share.
type page struct {
	Title   string
	Heading string
	Message string

	// Badge is the mark above the heading; the confirm page has none.
	Badge      string
	BadgeColor template.CSS

	// FormAction is the signed address the confirm button posts to. Set, the
	// page asks; empty, it links to ManageURL if there is one.
	FormAction  string
	ManageURL   string
	ManageLabel string
}

func writeConfirmPage(w http.ResponseWriter, r *http.Request, message string) {
	writePage(w, r, http.StatusOK, page{
		Title:   "Unsubscribe",
		Heading: "Unsubscribe?",
		Message: message,
		// The signature travels in the query string, so the form posts to the
		// same path and query it was opened with.
		FormAction: r.URL.RequestURI(),
	})
}

// writeSuccess answers a completed unsubscribe. An empty manageURL means the
// site has no control to turn the category back on.
func writeSuccess(w http.ResponseWriter, r *http.Request, noun, manageURL string) {
	if !wantsPage(r) {
		writeJSON(w, r, http.StatusOK, map[string]any{"unsubscribed": true})
		return
	}
	message := "You’ve been unsubscribed from " + noun + "."
	if manageURL != "" {
		message += " You can re-enable this anytime in your notification settings."
	}
	writePage(w, r, http.StatusOK, page{
		Title:       "Unsubscribed",
		Heading:     "You’re unsubscribed",
		Message:     message,
		Badge:       "✓",
		BadgeColor:  "#d1fae5",
		ManageURL:   manageURL,
		ManageLabel: "Go to notification settings",
	})
}

func writeBadLink(w http.ResponseWriter, r *http.Request, manageURL string) {
	writeFailure(w, r, http.StatusBadRequest, manageURL, "Missing or invalid unsubscribe parameters.")
}

func writeRefusedLink(w http.ResponseWriter, r *http.Request, manageURL string) {
	writeFailure(w, r, http.StatusForbidden, manageURL, "This unsubscribe link is invalid or has been tampered with.")
}

func writeFailure(w http.ResponseWriter, r *http.Request, status int, manageURL, message string) {
	if !wantsPage(r) {
		writeJSON(w, r, status, map[string]any{"unsubscribed": false, "error": message})
		return
	}
	writePage(w, r, status, page{
		Title:       "Unsubscribe failed",
		Heading:     "Unsubscribe failed",
		Message:     message,
		Badge:       "!",
		BadgeColor:  "#fee2e2",
		ManageURL:   manageURL,
		ManageLabel: "Open notification settings",
	})
}

func writeJSON(w http.ResponseWriter, r *http.Request, status int, body map[string]any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	respond.SafeEncode(r.Context(), w, body)
}

func writePage(w http.ResponseWriter, r *http.Request, status int, p page) {
	var out bytes.Buffer
	if err := pageTemplate.Execute(&out, p); err != nil {
		logger.FromContext(r.Context()).Error("unsubscribe_page_render_failed", "error", err.Error())
		http.Error(w, p.Message, http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Security-Policy", pageCSP)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	respond.SafeWrite(r.Context(), w, out.Bytes())
}

// pageTemplate is self-contained: inline styles and no assets, since the API
// host serves none.
var pageTemplate = template.Must(template.New("unsubscribe").Parse(`<!DOCTYPE html>
<html lang="en">
<head>
    <meta charset="utf-8">
    <meta name="viewport" content="width=device-width, initial-scale=1.0">
    <meta name="robots" content="noindex, nofollow">
    <title>{{.Title}} | Psychic Homily</title>
</head>
<body style="font-family: -apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, 'Helvetica Neue', Arial, sans-serif; margin: 0; padding: 32px 16px; background: #fafafa; color: #1a1a1a;">
    <div style="max-width: 480px; margin: 48px auto; background: #ffffff; border: 1px solid #e5e5e5; border-radius: 12px; padding: 32px; text-align: center;">
        {{- if .Badge}}
        <div style="width: 56px; height: 56px; margin: 0 auto 16px; border-radius: 50%; background: {{.BadgeColor}}; display: flex; align-items: center; justify-content: center; font-size: 28px;">{{.Badge}}</div>
        {{- end}}
        <h1 style="margin: 0 0 12px; font-size: 22px; font-weight: 600;">{{.Heading}}</h1>
        <p style="margin: 0 0 24px; color: #555; line-height: 1.5;">{{.Message}}</p>
        {{- if .FormAction}}
        <form method="POST" action="{{.FormAction}}" style="margin: 0;">
            <input type="hidden" name="` + browserConfirmField + `" value="1">
            <button type="submit" style="display: inline-block; padding: 10px 20px; border: 0; border-radius: 8px; background: #f97316; color: #ffffff; font-size: 15px; font-weight: 600; cursor: pointer;">Yes, unsubscribe</button>
        </form>
        <p style="margin: 20px 0 0; color: #777; font-size: 14px;">Prefer to keep them? Close this page and nothing changes.</p>
        {{- else if .ManageURL}}
        <p style="margin: 0;">
            <a href="{{.ManageURL}}" style="display: inline-block; padding: 10px 20px; border-radius: 8px; background: #f97316; color: #ffffff; text-decoration: none; font-weight: 600;">{{.ManageLabel}}</a>
        </p>
        {{- end}}
    </div>
</body>
</html>`))
