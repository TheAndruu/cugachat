package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"cugachat/internal/attach"
	"cugachat/internal/auth"
	"cugachat/internal/chat"
	"cugachat/internal/store"
)

func pathInt(r *http.Request, name string) (int64, bool) {
	v, err := strconv.ParseInt(r.PathValue(name), 10, 64)
	return v, err == nil
}

// --- folders ---

func (s *Server) listFolders(w http.ResponseWriter, r *http.Request) {
	f, err := s.Store.ListFolders(r.Context(), auth.UserFrom(r.Context()).ID)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, f)
}

func cleanFolderName(n string) (string, bool) {
	n = strings.TrimSpace(n)
	return n, n != "" && len([]rune(n)) <= 60
}

func (s *Server) createFolder(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name string `json:"name"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	name, ok := cleanFolderName(req.Name)
	if !ok {
		writeError(w, http.StatusBadRequest, "folder name must be 1-60 characters")
		return
	}
	f, err := s.Store.CreateFolder(r.Context(), auth.UserFrom(r.Context()).ID, name)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, f)
}

func (s *Server) updateFolder(w http.ResponseWriter, r *http.Request) {
	id, ok := pathInt(r, "id")
	if !ok {
		writeError(w, http.StatusBadRequest, "bad id")
		return
	}
	var req struct {
		Name      *string `json:"name"`
		SortOrder *int    `json:"sort_order"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if req.Name != nil {
		n, ok := cleanFolderName(*req.Name)
		if !ok {
			writeError(w, http.StatusBadRequest, "folder name must be 1-60 characters")
			return
		}
		req.Name = &n
	}
	if err := s.Store.UpdateFolder(r.Context(), auth.UserFrom(r.Context()).ID, id, req.Name, req.SortOrder); err != nil {
		s.storeError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) deleteFolder(w http.ResponseWriter, r *http.Request) {
	id, ok := pathInt(r, "id")
	if !ok {
		writeError(w, http.StatusBadRequest, "bad id")
		return
	}
	if err := s.Store.DeleteFolder(r.Context(), auth.UserFrom(r.Context()).ID, id); err != nil {
		s.storeError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// --- conversations ---

func (s *Server) listConversations(w http.ResponseWriter, r *http.Request) {
	trash := r.URL.Query().Get("trash") == "1"
	cs, err := s.Store.ListConversations(r.Context(), auth.UserFrom(r.Context()).ID, trash)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, cs)
}

func (s *Server) createConversation(w http.ResponseWriter, r *http.Request) {
	u := auth.UserFrom(r.Context())
	var req struct {
		FolderID     *int64 `json:"folder_id"`
		ModelID      *int64 `json:"model_id"`
		SystemPrompt string `json:"system_prompt"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	c, err := s.Store.CreateConversation(r.Context(), u.ID, req.FolderID, req.ModelID, req.SystemPrompt)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, c)
}

func (s *Server) ownConversation(w http.ResponseWriter, r *http.Request) (*store.Conversation, bool) {
	c, err := s.Store.GetConversation(r.Context(), auth.UserFrom(r.Context()).ID, r.PathValue("id"))
	if err != nil {
		s.storeError(w, r, err)
		return nil, false
	}
	return c, true
}

func (s *Server) getConversation(w http.ResponseWriter, r *http.Request) {
	u := auth.UserFrom(r.Context())
	c, ok := s.ownConversation(w, r)
	if !ok {
		return
	}
	msgs, err := s.Store.ListMessages(r.Context(), c.ID)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if msgs == nil {
		msgs = []*store.Message{}
	}
	active := s.Chat.Hub.ActiveForConversation(c.ID)
	if active == nil {
		active = []string{}
	}
	sums, err := s.Store.ListSummaries(r.Context(), c.ID)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	forks, err := s.Store.ListForks(r.Context(), u.ID, c.ID)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	resp := map[string]any{"conversation": c, "messages": msgs, "summaries": sums, "active_generations": active, "forks": forks}
	if c.ForkedFromID != nil {
		src, err := s.Store.GetConversation(r.Context(), u.ID, *c.ForkedFromID)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			s.internalError(w, r, err)
			return
		}
		// Hide the banner while the source is in the trash (the link would
		// open a read-only chat with no restore control).
		if err == nil && src.DeletedAt == nil {
			mid := ""
			if c.ForkedFromMessageID != nil {
				mid = *c.ForkedFromMessageID
			}
			resp["forked_from"] = store.ForkLink{ConversationID: src.ID, Title: src.Title, MessageID: mid}
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) updateConversation(w http.ResponseWriter, r *http.Request) {
	u := auth.UserFrom(r.Context())
	var req struct {
		Title        *string `json:"title"`
		FolderID     *int64  `json:"folder_id"`
		Pinned       *bool   `json:"pinned"`
		ModelID      *int64  `json:"model_id"`
		SystemPrompt *string `json:"system_prompt"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if req.Title != nil {
		t := strings.TrimSpace(*req.Title)
		if len([]rune(t)) > 120 {
			t = string([]rune(t)[:120])
		}
		req.Title = &t
	}
	err := s.Store.UpdateConversation(r.Context(), u.ID, r.PathValue("id"), store.ConversationPatch{
		Title: req.Title, FolderID: req.FolderID, Pinned: req.Pinned, ModelID: req.ModelID, SystemPrompt: req.SystemPrompt})
	if err != nil {
		s.storeError(w, r, err)
		return
	}
	c, err := s.Store.GetConversation(r.Context(), u.ID, r.PathValue("id"))
	if err != nil {
		s.storeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, c)
}

func (s *Server) trashConversation(w http.ResponseWriter, r *http.Request) {
	u := auth.UserFrom(r.Context())
	id := r.PathValue("id")
	for _, gid := range s.Chat.Hub.ActiveForConversation(id) {
		if g := s.Chat.Hub.Get(gid); g != nil && g.UserID == u.ID {
			g.Cancel()
		}
	}
	if err := s.Store.TrashConversation(r.Context(), u.ID, id); err != nil {
		s.storeError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) restoreConversation(w http.ResponseWriter, r *http.Request) {
	if err := s.Store.RestoreConversation(r.Context(), auth.UserFrom(r.Context()).ID, r.PathValue("id")); err != nil {
		s.storeError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) deleteConversationPermanently(w http.ResponseWriter, r *http.Request) {
	u := auth.UserFrom(r.Context())
	c, ok := s.ownConversation(w, r)
	if !ok {
		return
	}
	if c.DeletedAt == nil {
		writeError(w, http.StatusBadRequest, "move the chat to the trash first")
		return
	}
	if _, err := s.Store.DeleteConversationsPermanently(r.Context(), s.UploadsDir, u.ID, []string{c.ID}); err != nil {
		s.internalError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) emptyTrash(w http.ResponseWriter, r *http.Request) {
	u := auth.UserFrom(r.Context())
	ids, err := s.Store.TrashedIDs(r.Context(), u.ID)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	n, err := s.Store.DeleteConversationsPermanently(r.Context(), s.UploadsDir, u.ID, ids)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"deleted": n})
}

// --- messages & generations ---

// usableModel loads a model and checks it may be used under current policy.
// contextEstimate estimates the context the next reply would send:
// GET /api/context?model_id=1[&conversation_id=…&leaf_id=…][&web=1]
func (s *Server) contextEstimate(w http.ResponseWriter, r *http.Request) {
	u := auth.UserFrom(r.Context())
	q := r.URL.Query()
	modelID, err := strconv.ParseInt(q.Get("model_id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "model_id is required")
		return
	}
	m, ok := s.usableModel(w, r, modelID)
	if !ok {
		return
	}
	var c *store.Conversation
	if id := q.Get("conversation_id"); id != "" {
		if c, err = s.Store.GetConversation(r.Context(), u.ID, id); err != nil {
			s.storeError(w, r, err)
			return
		}
	}
	est, err := s.Chat.EstimateContext(r.Context(), u, c, m, q.Get("leaf_id"), q.Get("web") == "1")
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, est)
}

func (s *Server) usableModel(w http.ResponseWriter, r *http.Request, id int64) (*store.Model, bool) {
	sys, err := s.Store.GetSystemSettings(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return nil, false
	}
	m, err := s.Store.GetModel(r.Context(), id)
	if err != nil || !m.Usable(sys.ZDROnly) {
		writeError(w, http.StatusBadRequest, "that model isn't available; pick another")
		return nil, false
	}
	return m, true
}

func (s *Server) busy(w http.ResponseWriter, convID string) bool {
	if len(s.Chat.Hub.ActiveForConversation(convID)) > 0 {
		writeError(w, http.StatusConflict, "a reply is still being written in this chat")
		return true
	}
	return false
}

func (s *Server) sendMessage(w http.ResponseWriter, r *http.Request) {
	u := auth.UserFrom(r.Context())
	c, ok := s.ownConversation(w, r)
	if !ok {
		return
	}
	var req struct {
		Content       string   `json:"content"`
		ParentID      *string  `json:"parent_id"` // null starts at the root (first message, or editing it)
		AttachmentIDs []string `json:"attachment_ids"`
		ModelID       int64    `json:"model_id"`
		WebSearch     bool     `json:"web_search"`
		// ReasoningEffort: "", "none", "low", "medium" or "high"; nil keeps
		// the chat's current choice.
		ReasoningEffort *string `json:"reasoning_effort"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if strings.TrimSpace(req.Content) == "" && len(req.AttachmentIDs) == 0 {
		writeError(w, http.StatusBadRequest, "message is empty")
		return
	}
	if len(req.Content) > 200_000 {
		writeError(w, http.StatusBadRequest, "message is too long")
		return
	}
	if len(req.AttachmentIDs) > 10 {
		writeError(w, http.StatusBadRequest, "at most 10 attachments per message")
		return
	}
	if c.DeletedAt != nil {
		writeError(w, http.StatusBadRequest, "restore this chat from the trash first")
		return
	}
	m, ok := s.usableModel(w, r, req.ModelID)
	if !ok || s.busy(w, c.ID) {
		return
	}
	effort, ok := s.reasoningEffort(w, r, c, req.ReasoningEffort)
	if !ok {
		return
	}
	userMsg, asst, err := s.Store.CreateTurn(r.Context(), store.NewTurn{
		ConversationID: c.ID, UserID: u.ID, ParentID: req.ParentID, Content: req.Content,
		AttachmentIDs: req.AttachmentIDs, Provider: m.Provider, ModelName: m.Name, WebSearch: req.WebSearch,
	})
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusBadRequest, "the message you replied to no longer exists")
		return
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if c.ModelID == nil || *c.ModelID != m.ID {
		_ = s.Store.UpdateConversation(r.Context(), u.ID, c.ID, store.ConversationPatch{ModelID: &m.ID})
	}
	// Reload attachments onto the user message for the response.
	if all, err := s.Store.ListMessages(r.Context(), c.ID); err == nil {
		for _, x := range all {
			if x.ID == userMsg.ID {
				userMsg = x
			}
		}
	}
	s.Chat.Start(chat.StartParams{User: u, Conv: c, Assistant: asst, Model: m, WebSearch: req.WebSearch, ReasoningEffort: effort})
	writeJSON(w, http.StatusCreated, map[string]any{"user_message": userMsg, "assistant_message": asst})
}

func (s *Server) regenerate(w http.ResponseWriter, r *http.Request) {
	u := auth.UserFrom(r.Context())
	c, ok := s.ownConversation(w, r)
	if !ok {
		return
	}
	var req struct {
		ModelID         int64   `json:"model_id"`
		WebSearch       *bool   `json:"web_search"`
		ReasoningEffort *string `json:"reasoning_effort"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	old, err := s.Store.GetMessage(r.Context(), r.PathValue("mid"))
	if err != nil || old.ConversationID != c.ID || old.Role != "assistant" || old.ParentID == nil {
		writeError(w, http.StatusNotFound, "message not found")
		return
	}
	if c.DeletedAt != nil {
		writeError(w, http.StatusBadRequest, "restore this chat from the trash first")
		return
	}
	m, ok := s.usableModel(w, r, req.ModelID)
	if !ok || s.busy(w, c.ID) {
		return
	}
	effort, ok := s.reasoningEffort(w, r, c, req.ReasoningEffort)
	if !ok {
		return
	}
	web := old.WebSearch
	if req.WebSearch != nil {
		web = *req.WebSearch
	}
	asst, err := s.Store.CreateRegeneration(r.Context(), c.ID, *old.ParentID, m.Provider, m.Name, web)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	s.Chat.Start(chat.StartParams{User: u, Conv: c, Assistant: asst, Model: m, WebSearch: web, ReasoningEffort: effort})
	writeJSON(w, http.StatusCreated, map[string]any{"assistant_message": asst})
}

// forkConversation copies the branch up to an assistant reply into a new,
// independent chat. The new chat starts untitled with an empty composer.
func (s *Server) forkConversation(w http.ResponseWriter, r *http.Request) {
	u := auth.UserFrom(r.Context())
	c, ok := s.ownConversation(w, r)
	if !ok {
		return
	}
	old, err := s.Store.GetMessage(r.Context(), r.PathValue("mid"))
	if err != nil || old.ConversationID != c.ID || old.Role != "assistant" {
		writeError(w, http.StatusNotFound, "message not found")
		return
	}
	if c.DeletedAt != nil {
		writeError(w, http.StatusBadRequest, "restore this chat from the trash first")
		return
	}
	if old.Status == "streaming" {
		writeError(w, http.StatusConflict, "wait for this reply to finish first")
		return
	}
	fork, err := s.Store.ForkConversation(r.Context(), u.ID, c.ID, old.ID)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "message not found")
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, fork)
}

// setLeaf switches the visible branch: the given message becomes part of
// the path, continuing down its most recent descendants.
func (s *Server) setLeaf(w http.ResponseWriter, r *http.Request) {
	u := auth.UserFrom(r.Context())
	c, ok := s.ownConversation(w, r)
	if !ok {
		return
	}
	var req struct {
		MessageID string `json:"message_id"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	all, err := s.Store.ListMessages(r.Context(), c.ID)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	leaf := store.DeepestLeaf(all, req.MessageID)
	if err := s.Store.SetCurrentLeaf(r.Context(), u.ID, c.ID, leaf); err != nil {
		s.storeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"current_leaf_id": leaf})
}

// streamGeneration follows a generation over Server-Sent Events. Event ids
// are positions in the replay buffer, so EventSource reconnects resume
// exactly where they left off (via Last-Event-ID).
func (s *Server) streamGeneration(w http.ResponseWriter, r *http.Request) {
	u := auth.UserFrom(r.Context())
	id := r.PathValue("id")
	rc := http.NewResponseController(w)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")

	g := s.Chat.Hub.Get(id)
	if g == nil || g.UserID != u.ID {
		// Finished long ago (or the server restarted): send the saved message.
		msg, err := s.Store.GetMessage(r.Context(), id)
		if err != nil {
			writeError(w, http.StatusNotFound, "not found")
			return
		}
		if _, err := s.Store.GetConversation(r.Context(), u.ID, msg.ConversationID); err != nil {
			writeError(w, http.StatusNotFound, "not found")
			return
		}
		if msg.Status == "streaming" {
			msg.Status = "interrupted"
		}
		w.WriteHeader(http.StatusOK)
		writeSSE(w, 0, chat.Event{Type: "done", Data: msg})
		_ = rc.Flush()
		return
	}

	from := 0
	if v := r.Header.Get("Last-Event-ID"); v != "" {
		from, _ = strconv.Atoi(v)
	} else if v := r.URL.Query().Get("from"); v != "" {
		from, _ = strconv.Atoi(v)
	}
	w.WriteHeader(http.StatusOK)
	// Tell EventSource to retry quickly after a dropped connection.
	fmt.Fprint(w, "retry: 1500\n\n")
	_ = rc.Flush()
	heartbeat := time.NewTicker(sseHeartbeat)
	defer heartbeat.Stop()
	for {
		evs, done, changed := g.Since(from)
		for _, e := range evs {
			from++
			writeSSE(w, from, e)
		}
		if len(evs) > 0 {
			if err := rc.Flush(); err != nil {
				return
			}
		}
		if done {
			return
		}
		select {
		case <-changed:
		case <-heartbeat.C:
			// A named event (not an SSE comment) so the page can see it and
			// reconnect when they stop. No id: it isn't part of the replay.
			fmt.Fprint(w, "event: ping\ndata: {}\n\n")
			if err := rc.Flush(); err != nil {
				return
			}
		case <-r.Context().Done():
			return
		}
	}
}

// sseHeartbeat is how often a quiet stream sends a ping. The page reconnects
// after about two missed pings (see Chat.svelte). A variable so tests can
// shorten it.
var sseHeartbeat = 15 * time.Second

func writeSSE(w io.Writer, id int, e chat.Event) {
	b, _ := json.Marshal(e.Data)
	fmt.Fprintf(w, "id: %d\nevent: %s\ndata: %s\n\n", id, e.Type, b)
}

func (s *Server) stopGeneration(w http.ResponseWriter, r *http.Request) {
	g := s.Chat.Hub.Get(r.PathValue("id"))
	if g == nil || g.UserID != auth.UserFrom(r.Context()).ID {
		w.WriteHeader(http.StatusNoContent) // already finished
		return
	}
	g.Cancel()
	w.WriteHeader(http.StatusNoContent)
}

// --- attachments ---

func (s *Server) uploadAttachment(w http.ResponseWriter, r *http.Request) {
	u := auth.UserFrom(r.Context())
	r.Body = http.MaxBytesReader(w, r.Body, attach.MaxFileBytes+(1<<20))
	file, hdr, err := r.FormFile("file")
	if err != nil {
		writeError(w, http.StatusBadRequest, "upload a file in the \"file\" field (max 20 MB)")
		return
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, attach.MaxFileBytes+1))
	if err != nil {
		writeError(w, http.StatusBadRequest, "could not read upload")
		return
	}
	a, err := attach.Save(r.Context(), s.Store, s.UploadsDir, u.ID, hdr.Filename, data)
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, a)
}

func (s *Server) getAttachment(w http.ResponseWriter, r *http.Request) {
	a, err := s.Store.GetAttachment(r.Context(), auth.UserFrom(r.Context()).ID, r.PathValue("id"))
	if err != nil {
		s.storeError(w, r, err)
		return
	}
	f, err := os.Open(filepath.Join(s.UploadsDir, a.Path))
	if err != nil {
		writeError(w, http.StatusNotFound, "file missing")
		return
	}
	defer f.Close()
	w.Header().Set("Content-Type", a.Mime)
	w.Header().Set("Cache-Control", "private, max-age=86400")
	disp := "inline"
	if a.Kind != "image" {
		disp = "attachment"
	}
	w.Header().Set("Content-Disposition", fmt.Sprintf("%s; filename=%q", disp, a.Filename))
	http.ServeContent(w, r, "", time.UnixMilli(a.CreatedAt), f)
}

func (s *Server) deleteAttachment(w http.ResponseWriter, r *http.Request) {
	a, err := s.Store.DeleteUnsentAttachment(r.Context(), auth.UserFrom(r.Context()).ID, r.PathValue("id"))
	if err != nil {
		s.storeError(w, r, err)
		return
	}
	_ = os.Remove(filepath.Join(s.UploadsDir, a.Path))
	w.WriteHeader(http.StatusNoContent)
}

// --- search & export ---

func (s *Server) search(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if len(q) > 200 {
		q = q[:200]
	}
	hits, err := s.Store.Search(r.Context(), auth.UserFrom(r.Context()).ID, q, 30)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, hits)
}

func (s *Server) export(w http.ResponseWriter, r *http.Request) {
	u := auth.UserFrom(r.Context())
	convs, err := s.Store.ExportUser(r.Context(), u.ID)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	name := fmt.Sprintf("cugachat-%s-%s.json", u.Username, time.Now().Format("2006-01-02"))
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", name))
	writeJSON(w, http.StatusOK, map[string]any{
		"exported_at":   time.Now().UTC().Format(time.RFC3339),
		"user":          u.Username,
		"conversations": convs,
	})
}

// reasoningEffort validates a requested effort and remembers it on the chat.
// nil means "keep the chat's current choice".
func (s *Server) reasoningEffort(w http.ResponseWriter, r *http.Request, c *store.Conversation, req *string) (string, bool) {
	if req == nil {
		return c.ReasoningEffort, true
	}
	switch *req {
	case "", "none", "low", "medium", "high":
	default:
		writeError(w, http.StatusBadRequest, "reasoning_effort must be none, low, medium, high or empty")
		return "", false
	}
	if *req != c.ReasoningEffort {
		u := auth.UserFrom(r.Context())
		if err := s.Store.UpdateConversation(r.Context(), u.ID, c.ID, store.ConversationPatch{ReasoningEffort: req}); err != nil {
			s.internalError(w, r, err)
			return "", false
		}
		c.ReasoningEffort = *req
	}
	return *req, true
}
