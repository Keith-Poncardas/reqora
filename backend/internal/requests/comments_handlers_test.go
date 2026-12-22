package requests_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"reqora/backend/internal/audit"
	"reqora/backend/internal/requests"
)

func createRequestViaAPI(t *testing.T, h *testHarness, projectID uuid.UUID, actor testActor, body string) requests.RequestDTO {
	t.Helper()
	rec := h.doJSON(http.MethodPost, "/api/projects/"+projectID.String()+"/requests", &actor, body)
	if rec.Code != http.StatusCreated {
		t.Fatalf("seed request failed: %d %s", rec.Code, rec.Body.String())
	}
	var env struct {
		Request requests.RequestDTO `json:"request"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode seeded request: %v", err)
	}
	return env.Request
}

func TestCommentsHandlers_LifecycleRBACIsolationAndHooks(t *testing.T) {
	h := newTestHarness(t)

	var createdHookCount int
	var lastHookCount int
	var deletedHookCount int
	h.requestsSvc.OnCommentCreated = func(_ context.Context, _ requests.RequestComment, count int) {
		createdHookCount++
		lastHookCount = count
	}
	h.requestsSvc.OnCommentDeleted = func(_ context.Context, _, _, _, _ uuid.UUID, count int) {
		deletedHookCount++
		lastHookCount = count
	}

	// Seed a request in Project A and a separate request in Project B.
	reqA := createRequestViaAPI(t, h, h.projectA, h.clientA, `{"title":"Export fails","description":"CSV breaks on Safari","request_type":"bug_report"}`)
	reqB := createRequestViaAPI(t, h, h.projectB, h.outsider, `{"title":"Billing issue","description":"Tax column off","request_type":"bug_report"}`)

	// Transition reqA to in_progress so we prove comments work across non-Submitted statuses too.
	h.requestsRepo.setStatus(uuid.MustParse(reqA.ID), requests.StatusInProgress)

	commentsBaseA := "/api/projects/" + h.projectA.String() + "/requests/" + reqA.ID + "/comments"

	// 1. Unauthenticated caller receives 401.
	if rec := h.doJSON(http.MethodGet, commentsBaseA, nil, ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unauthenticated list comments, got %d", rec.Code)
	}

	// 2. Non-member (outsider) receives 404 anti-enumeration.
	if rec := h.doJSON(http.MethodGet, commentsBaseA, &h.outsider, ""); rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for non-member list comments, got %d", rec.Code)
	}

	// 3. Cross-project requestId access rejected with 404 request_not_found.
	crossPath := "/api/projects/" + h.projectA.String() + "/requests/" + reqB.ID + "/comments"
	if rec := h.doJSON(http.MethodGet, crossPath, &h.clientA, ""); rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for cross-project GET comments, got %d", rec.Code)
	}
	if rec := h.doJSON(http.MethodPost, crossPath, &h.clientA, `{"body":"Trying cross-project post"}`); rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for cross-project POST comment, got %d", rec.Code)
	}

	// 4. Unknown fields (priority, author_id) rejected with 400.
	if rec := h.doJSON(http.MethodPost, commentsBaseA, &h.clientA, `{"body":"Hi","priority":"urgent"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for injected priority field, got %d", rec.Code)
	}
	if rec := h.doJSON(http.MethodPost, commentsBaseA, &h.clientA, `{"body":"   "}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for blank comment body, got %d", rec.Code)
	}

	// 5. Client A, assigned Developer, and Owner post comments (including XSS payload sanitization).
	post1 := h.doJSON(http.MethodPost, commentsBaseA, &h.clientA, `{"body":"<script>alert(1)</script>Reproduced on **Safari 18**"}`)
	if post1.Code != http.StatusCreated {
		t.Fatalf("expected 201 for clientA comment, got %d: %s", post1.Code, post1.Body.String())
	}
	if post1.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("expected Cache-Control: no-store on comment response")
	}
	var env1 struct {
		Comment          requests.RequestCommentDTO `json:"comment"`
		CommentCount     int                        `json:"comment_count"`
		RequestUpdatedAt string                     `json:"request_updated_at"`
	}
	if err := json.Unmarshal(post1.Body.Bytes(), &env1); err != nil {
		t.Fatalf("decode post1: %v", err)
	}
	if strings.Contains(env1.Comment.Body, "<script") || env1.Comment.AuthorRole != "client" || !env1.Comment.CanDelete || env1.CommentCount != 1 || env1.RequestUpdatedAt == "" {
		t.Fatalf("unexpected post1 payload: %+v", env1)
	}

	post2 := h.doJSON(http.MethodPost, commentsBaseA, &h.dev, `{"body":"Investigating now. Check [docs](https://example.com/fix)."}`)
	if post2.Code != http.StatusCreated {
		t.Fatalf("expected 201 for dev comment, got %d: %s", post2.Code, post2.Body.String())
	}
	var env2 struct {
		Comment      requests.RequestCommentDTO `json:"comment"`
		CommentCount int                        `json:"comment_count"`
	}
	_ = json.Unmarshal(post2.Body.Bytes(), &env2)
	if env2.Comment.AuthorRole != "developer" || env2.CommentCount != 2 {
		t.Fatalf("unexpected dev comment payload: %+v", env2)
	}

	post3 := h.doJSON(http.MethodPost, commentsBaseA, &h.owner, `{"body":"Owner note for release checklist."}`)
	if post3.Code != http.StatusCreated {
		t.Fatalf("expected 201 for owner comment, got %d: %s", post3.Code, post3.Body.String())
	}
	var env3 struct {
		Comment      requests.RequestCommentDTO `json:"comment"`
		CommentCount int                        `json:"comment_count"`
	}
	_ = json.Unmarshal(post3.Body.Bytes(), &env3)
	if env3.Comment.AuthorRole != "owner" || env3.CommentCount != 3 {
		t.Fatalf("unexpected owner comment payload: %+v", env3)
	}

	if createdHookCount != 3 || lastHookCount != 3 {
		t.Fatalf("expected OnCommentCreated called 3 times with count=3, got calls=%d count=%d", createdHookCount, lastHookCount)
	}

	// 6. GET lists chronological comments with viewer-scoped can_delete flags.
	listRec := h.doJSON(http.MethodGet, commentsBaseA, &h.clientA, "")
	if listRec.Code != http.StatusOK {
		t.Fatalf("expected 200 listing comments, got %d: %s", listRec.Code, listRec.Body.String())
	}
	var listEnv struct {
		Comments []requests.RequestCommentDTO `json:"comments"`
	}
	_ = json.Unmarshal(listRec.Body.Bytes(), &listEnv)
	if len(listEnv.Comments) != 3 {
		t.Fatalf("expected 3 chronological comments, got %d", len(listEnv.Comments))
	}
	if listEnv.Comments[0].ID != env1.Comment.ID || !listEnv.Comments[0].CanDelete {
		t.Fatalf("expected clientA comment first with can_delete=true, got %+v", listEnv.Comments[0])
	}
	if listEnv.Comments[1].ID != env2.Comment.ID || listEnv.Comments[1].CanDelete {
		t.Fatalf("expected dev comment second with can_delete=false for clientA, got %+v", listEnv.Comments[1])
	}
	if listEnv.Comments[2].ID != env3.Comment.ID || listEnv.Comments[2].CanDelete {
		t.Fatalf("expected owner comment third with can_delete=false for clientA, got %+v", listEnv.Comments[2])
	}

	// 7. Author-only soft-delete: Owner, Dev, and Client B cannot delete Client A's comment (403).
	deletePath1 := commentsBaseA + "/" + env1.Comment.ID
	for _, actor := range []*testActor{&h.owner, &h.dev, &h.clientB} {
		if rec := h.doJSON(http.MethodDelete, deletePath1, actor, ""); rec.Code != http.StatusForbidden {
			t.Fatalf("expected 403 when %s tries to delete clientA's comment, got %d", actor.user.FullName, rec.Code)
		}
	}

	// Cross-request comment delete returns 404.
	reqA2 := createRequestViaAPI(t, h, h.projectA, h.clientB, `{"title":"Other req","description":"Other body","request_type":"other"}`)
	wrongReqDel := "/api/projects/" + h.projectA.String() + "/requests/" + reqA2.ID + "/comments/" + env1.Comment.ID
	if rec := h.doJSON(http.MethodDelete, wrongReqDel, &h.clientA, ""); rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 deleting comment under wrong requestId, got %d", rec.Code)
	}

	// Author soft-deletes own comment -> 200 + count decremented to 2 + hook fired.
	delRec := h.doJSON(http.MethodDelete, deletePath1, &h.clientA, "")
	if delRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on author soft-delete, got %d: %s", delRec.Code, delRec.Body.String())
	}
	var delEnv struct {
		DeletedCommentID string `json:"deleted_comment_id"`
		CommentCount     int    `json:"comment_count"`
		RequestUpdatedAt string `json:"request_updated_at"`
	}
	_ = json.Unmarshal(delRec.Body.Bytes(), &delEnv)
	if delEnv.DeletedCommentID != env1.Comment.ID || delEnv.CommentCount != 2 || delEnv.RequestUpdatedAt == "" {
		t.Fatalf("unexpected delete response: %+v", delEnv)
	}
	if deletedHookCount != 1 || lastHookCount != 2 {
		t.Fatalf("expected OnCommentDeleted called once with count=2, got calls=%d count=%d", deletedHookCount, lastHookCount)
	}

	// Re-deleting already soft-deleted comment returns 404.
	if rec := h.doJSON(http.MethodDelete, deletePath1, &h.clientA, ""); rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 deleting already soft-deleted comment, got %d", rec.Code)
	}

	// 8. Withdrawn request rejects comment list and creation with 404.
	wdRec := h.doJSON(http.MethodPost, "/api/projects/"+h.projectA.String()+"/requests/"+reqA2.ID+"/withdraw", &h.clientB, "")
	if wdRec.Code != http.StatusOK {
		t.Fatalf("withdraw reqA2 failed: %d", wdRec.Code)
	}
	wdComments := "/api/projects/" + h.projectA.String() + "/requests/" + reqA2.ID + "/comments"
	if rec := h.doJSON(http.MethodGet, wdComments, &h.clientA, ""); rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 listing comments on withdrawn request, got %d", rec.Code)
	}
	if rec := h.doJSON(http.MethodPost, wdComments, &h.clientA, `{"body":"Blocked"}`); rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 posting comment on withdrawn request, got %d", rec.Code)
	}

	// 9. Archived project allows GET (with can_delete=false) and rejects POST/DELETE with 409.
	h.projectsRepo.setArchived(h.projectA, true)
	archList := h.doJSON(http.MethodGet, commentsBaseA, &h.dev, "")
	if archList.Code != http.StatusOK {
		t.Fatalf("expected 200 reading archived project comments, got %d", archList.Code)
	}
	var archEnv struct {
		Comments []requests.RequestCommentDTO `json:"comments"`
	}
	_ = json.Unmarshal(archList.Body.Bytes(), &archEnv)
	if len(archEnv.Comments) != 2 || archEnv.Comments[0].CanDelete {
		t.Fatalf("expected 2 archived comments with can_delete=false, got %+v", archEnv.Comments)
	}
	if rec := h.doJSON(http.MethodPost, commentsBaseA, &h.dev, `{"body":"Blocked archived"}`); rec.Code != http.StatusConflict {
		t.Fatalf("expected 409 posting comment in archived project, got %d", rec.Code)
	}
	if rec := h.doJSON(http.MethodDelete, commentsBaseA+"/"+env2.Comment.ID, &h.dev, ""); rec.Code != http.StatusConflict {
		t.Fatalf("expected 409 deleting comment in archived project, got %d", rec.Code)
	}

	// 10. Audit events emitted for created (3) and deleted (1).
	if got := h.auditRec.countByType(audit.EventRequestCommentCreated); got != 3 {
		t.Fatalf("expected 3 request.comment_created audit events, got %d", got)
	}
	if got := h.auditRec.countByType(audit.EventRequestCommentDeleted); got != 1 {
		t.Fatalf("expected 1 request.comment_deleted audit event, got %d", got)
	}
}
