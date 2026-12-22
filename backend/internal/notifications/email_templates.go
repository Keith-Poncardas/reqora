package notifications

import (
	"bytes"
	"fmt"
	"html/template"
	"net/url"
	"strings"

	"github.com/google/uuid"

	"reqora/backend/internal/mailer"
)

// emailTemplateData contains strictly plain-text values automatically escaped
// by Go's html/template when rendering multipart transactional emails.
type emailTemplateData struct {
	RecipientName string
	ProjectName   string
	Heading       string
	Summary       string
	DetailLabel   string
	DetailText    string
	ActionLabel   string
	ActionURL     string
	SettingsURL   string
}

var notificationHTMLTemplate = template.Must(template.New("notification_email").Parse(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>{{.Heading}}</title>
</head>
<body style="margin:0;padding:24px;background-color:#f4f4f5;font-family:Inter,-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,sans-serif;color:#09090b;">
  <table role="presentation" cellpadding="0" cellspacing="0" width="100%" style="max-width:560px;margin:0 auto;background-color:#ffffff;border:1px solid #e4e4e7;border-radius:8px;">
    <tr>
      <td style="padding:24px 24px 16px 24px;border-bottom:1px solid #e4e4e7;">
        <div style="font-size:15px;font-weight:600;letter-spacing:-0.02em;color:#09090b;">Reqora{{if .ProjectName}} &middot; <span style="font-weight:500;color:#52525b;">{{.ProjectName}}</span>{{end}}</div>
      </td>
    </tr>
    <tr>
      <td style="padding:24px;">
        <h1 style="margin:0 0 12px 0;font-size:18px;line-height:1.35;font-weight:600;color:#09090b;">{{.Heading}}</h1>
        <p style="margin:0 0 16px 0;font-size:14px;line-height:1.55;color:#27272a;">{{.Summary}}</p>
        {{if .DetailText}}
        <div style="margin:0 0 20px 0;padding:12px 14px;background-color:#f4f4f5;border:1px solid #e4e4e7;border-radius:6px;">
          {{if .DetailLabel}}<div style="margin:0 0 4px 0;font-size:12px;font-weight:600;color:#52525b;">{{.DetailLabel}}</div>{{end}}
          <div style="font-size:14px;line-height:1.5;color:#18181b;white-space:pre-wrap;">{{.DetailText}}</div>
        </div>
        {{end}}
        {{if .ActionURL}}
        <p style="margin:0 0 8px 0;">
          <a href="{{.ActionURL}}" style="display:inline-block;padding:10px 16px;background-color:#18181b;color:#fafafa;text-decoration:none;font-size:14px;font-weight:500;border-radius:6px;">{{.ActionLabel}}</a>
        </p>
        {{end}}
      </td>
    </tr>
    <tr>
      <td style="padding:16px 24px;border-top:1px solid #e4e4e7;font-size:12px;line-height:1.5;color:#71717a;">
        You received this email because email notifications are enabled for your Reqora account. You can mute email notifications anytime in Reqora Settings{{if .SettingsURL}} ({{.SettingsURL}}){{end}}.
      </td>
    </tr>
  </table>
</body>
</html>`))

// BuildDeepLink constructs a clean, encoded frontend URL for email CTA links
// given appPublicURL (e.g. "https://reqora.vercel.app"). Returns "" when no
// base URL is configured.
func BuildDeepLink(appPublicURL string, path string, query url.Values) string {
	base := strings.TrimRight(strings.TrimSpace(appPublicURL), "/")
	if base == "" {
		return ""
	}
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	full := base + path
	if len(query) > 0 {
		full += "?" + query.Encode()
	}
	return full
}

// buildProjectRequestURL returns the deep-link URL opening a specific request's
// detail drawer on the project's Kanban board.
func buildProjectRequestURL(appPublicURL string, projectID, requestID uuid.UUID) string {
	q := url.Values{}
	q.Set("tab", "board")
	q.Set("request", requestID.String())
	return BuildDeepLink(appPublicURL, "/projects/"+url.PathEscape(projectID.String()), q)
}

// buildProjectChatURL returns the deep-link URL opening a project's Chat tab.
func buildProjectChatURL(appPublicURL string, projectID uuid.UUID) string {
	q := url.Values{}
	q.Set("tab", "chat")
	return BuildDeepLink(appPublicURL, "/projects/"+url.PathEscape(projectID.String()), q)
}

// buildProjectURL returns the deep-link URL opening a project's default Board tab.
func buildProjectURL(appPublicURL string, projectID uuid.UUID) string {
	return BuildDeepLink(appPublicURL, "/projects/"+url.PathEscape(projectID.String()), nil)
}

// buildApprovalsURL returns the deep-link URL opening the Owner/Developer
// pending access approvals view.
func buildApprovalsURL(appPublicURL string) string {
	return BuildDeepLink(appPublicURL, "/admin/approvals", nil)
}

// buildAuditLogsURL returns the deep-link URL opening the Owner-only Audit Logs
// viewer, optionally pre-filtered to a specific structured event_type.
func buildAuditLogsURL(appPublicURL, eventType string) string {
	var q url.Values
	if trimmed := strings.TrimSpace(eventType); trimmed != "" {
		q = url.Values{}
		q.Set("event_type", trimmed)
	}
	return BuildDeepLink(appPublicURL, "/admin/audit-logs", q)
}

// RenderTransactionalEmail builds a sanitized multipart (text/plain + escaped
// text/html) mailer.Message ready to be enqueued onto mailer.AsyncMailer.
func RenderTransactionalEmail(to, subject, category string, data emailTemplateData) mailer.Message {
	cleanSubject := mailer.SanitizeHeaderValue(subject)
	if data.ActionLabel == "" {
		data.ActionLabel = "Open in Reqora"
	}

	var textBuf strings.Builder
	if data.ProjectName != "" {
		textBuf.WriteString("Reqora — ")
		textBuf.WriteString(data.ProjectName)
		textBuf.WriteString("\n\n")
	} else {
		textBuf.WriteString("Reqora\n\n")
	}
	textBuf.WriteString(data.Heading)
	textBuf.WriteString("\n\n")
	textBuf.WriteString(data.Summary)
	if data.DetailText != "" {
		textBuf.WriteString("\n\n")
		if data.DetailLabel != "" {
			textBuf.WriteString(data.DetailLabel)
			textBuf.WriteString(": ")
		}
		textBuf.WriteString(data.DetailText)
	}
	if data.ActionURL != "" {
		textBuf.WriteString("\n\n")
		textBuf.WriteString(data.ActionLabel)
		textBuf.WriteString(": ")
		textBuf.WriteString(data.ActionURL)
	}
	textBuf.WriteString("\n\n---\nYou can mute email notifications anytime in Reqora Settings.")

	var htmlBuf bytes.Buffer
	if err := notificationHTMLTemplate.Execute(&htmlBuf, data); err != nil {
		// Fall back cleanly to plain-text-only email if template execution fails.
		return mailer.Message{
			To:       strings.TrimSpace(to),
			Subject:  cleanSubject,
			TextBody: textBuf.String(),
			Category: category,
		}
	}

	return mailer.Message{
		To:       strings.TrimSpace(to),
		Subject:  cleanSubject,
		TextBody: textBuf.String(),
		HTMLBody: htmlBuf.String(),
		Category: category,
	}
}

// formatRequestTypeLabel converts a canonical request_type code to client-friendly text.
func formatRequestTypeLabel(raw string) string {
	switch raw {
	case "bug_report":
		return "Bug Report"
	case "feature_request":
		return "Feature Request"
	case "quick_fix":
		return "Quick Fix"
	case "improvement":
		return "Improvement"
	case "general_concern":
		return "General Concern"
	case "other":
		return "Other"
	default:
		return "Request"
	}
}

// formatRequestStatusLabel converts a canonical Kanban status code to client-friendly text.
func formatRequestStatusLabel(raw string) string {
	switch raw {
	case "submitted":
		return "Submitted"
	case "under_review":
		return "Under Review"
	case "in_progress":
		return "In Progress"
	case "ready_for_testing":
		return "Ready for Testing"
	case "completed":
		return "Completed"
	case "declined":
		return "Declined"
	default:
		return fmt.Sprintf("%s", raw)
	}
}
