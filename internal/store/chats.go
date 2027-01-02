package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
)

// --- folders ---

type Folder struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	SortOrder int    `json:"sort_order"`
}

func (s *Store) ListFolders(ctx context.Context, userID int64) ([]Folder, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id, name, sort_order FROM folders WHERE user_id = ? ORDER BY sort_order, name COLLATE NOCASE`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Folder{}
	for rows.Next() {
		var f Folder
		if err := rows.Scan(&f.ID, &f.Name, &f.SortOrder); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

func (s *Store) CreateFolder(ctx context.Context, userID int64, name string) (*Folder, error) {
	res, err := s.DB.ExecContext(ctx, `INSERT INTO folders (user_id, name, sort_order, created_at)
		VALUES (?, ?, (SELECT COALESCE(MAX(sort_order), 0) + 1 FROM folders WHERE user_id = ?), ?)`, userID, name, userID, now())
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	var f Folder
	err = s.DB.QueryRowContext(ctx, `SELECT id, name, sort_order FROM folders WHERE id = ?`, id).Scan(&f.ID, &f.Name, &f.SortOrder)
	return &f, err
}

func (s *Store) UpdateFolder(ctx context.Context, userID, id int64, name *string, sortOrder *int) error {
	sets, args := []string{}, []any{}
	if name != nil {
		sets, args = append(sets, "name = ?"), append(args, *name)
	}
	if sortOrder != nil {
		sets, args = append(sets, "sort_order = ?"), append(args, *sortOrder)
	}
	if len(sets) == 0 {
		return nil
	}
	args = append(args, id, userID)
	res, err := s.DB.ExecContext(ctx, `UPDATE folders SET `+strings.Join(sets, ", ")+` WHERE id = ? AND user_id = ?`, args...)
	return affected(res, err)
}

// DeleteFolder removes the folder; its conversations move to "no folder".
func (s *Store) DeleteFolder(ctx context.Context, userID, id int64) error {
	res, err := s.DB.ExecContext(ctx, `DELETE FROM folders WHERE id = ? AND user_id = ?`, id, userID)
	return affected(res, err)
}

func (s *Store) folderOwned(ctx context.Context, userID, id int64) (bool, error) {
	var n int
	err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM folders WHERE id = ? AND user_id = ?`, id, userID).Scan(&n)
	return n > 0, err
}

// --- conversations ---

type Conversation struct {
	ID            string `json:"id"`
	UserID        int64  `json:"-"`
	FolderID      *int64 `json:"folder_id"`
	Title         string `json:"title"`
	ModelID       *int64 `json:"model_id"`
	SystemPrompt  string `json:"system_prompt"`
	CurrentLeafID string `json:"current_leaf_id"`
	Pinned        bool   `json:"pinned"`
	// ReasoningEffort is the effort last picked in this chat; "" = default.
	ReasoningEffort string `json:"reasoning_effort"`
	// ForkedFromID and ForkedFromMessageID record the source chat and reply
	// this chat was forked from, if any.
	ForkedFromID        *string `json:"forked_from_id,omitempty"`
	ForkedFromMessageID *string `json:"forked_from_message_id,omitempty"`
	CreatedAt           int64   `json:"created_at"`
	UpdatedAt           int64   `json:"updated_at"`
	DeletedAt           *int64  `json:"deleted_at,omitempty"`
}

// ForkLink describes a fork relationship from one chat's point of view.
// ConversationID and Title identify the other chat. MessageID is the reply
// where the fork happened: in the current chat for ListForks (outgoing
// "forked to" links), and in ConversationID for a chat's "forked from" link.
type ForkLink struct {
	ConversationID string `json:"conversation_id"`
	Title          string `json:"title"`
	MessageID      string `json:"message_id"`
}

const convCols = `id, user_id, folder_id, title, model_id, system_prompt, COALESCE(current_leaf_id, ''), pinned, reasoning_effort, forked_from_id, forked_from_message_id, created_at, updated_at, deleted_at`

func scanConv(row interface{ Scan(...any) error }) (*Conversation, error) {
	var c Conversation
	err := row.Scan(&c.ID, &c.UserID, &c.FolderID, &c.Title, &c.ModelID, &c.SystemPrompt, &c.CurrentLeafID, &c.Pinned,
		&c.ReasoningEffort, &c.ForkedFromID, &c.ForkedFromMessageID, &c.CreatedAt, &c.UpdatedAt, &c.DeletedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return &c, err
}

func (s *Store) CreateConversation(ctx context.Context, userID int64, folderID, modelID *int64, systemPrompt string) (*Conversation, error) {
	if folderID != nil {
		ok, err := s.folderOwned(ctx, userID, *folderID)
		if err != nil {
			return nil, err
		}
		if !ok {
			folderID = nil
		}
	}
	id, t := NewID(), now()
	_, err := s.DB.ExecContext(ctx, `INSERT INTO conversations (id, user_id, folder_id, model_id, system_prompt, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)`, id, userID, folderID, modelID, systemPrompt, t, t)
	if err != nil {
		return nil, err
	}
	return s.GetConversation(ctx, userID, id)
}

// GetConversation returns the user's conversation, including trashed ones.
func (s *Store) GetConversation(ctx context.Context, userID int64, id string) (*Conversation, error) {
	return scanConv(s.DB.QueryRowContext(ctx, `SELECT `+convCols+` FROM conversations WHERE id = ? AND user_id = ?`, id, userID))
}

func (s *Store) ListConversations(ctx context.Context, userID int64, trashed bool) ([]*Conversation, error) {
	cond := "deleted_at IS NULL"
	order := "pinned DESC, updated_at DESC"
	if trashed {
		cond, order = "deleted_at IS NOT NULL", "deleted_at DESC"
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT `+convCols+` FROM conversations WHERE user_id = ? AND `+cond+` ORDER BY `+order, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Conversation{}
	for rows.Next() {
		c, err := scanConv(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

type ConversationPatch struct {
	Title        *string
	FolderID     *int64 // 0 clears the folder
	Pinned       *bool
	ModelID      *int64
	SystemPrompt *string
	// ReasoningEffort: "", "none", "low", "medium" or "high".
	ReasoningEffort *string
}

func (s *Store) UpdateConversation(ctx context.Context, userID int64, id string, p ConversationPatch) error {
	sets, args := []string{}, []any{}
	if p.Title != nil {
		sets, args = append(sets, "title = ?"), append(args, *p.Title)
	}
	if p.FolderID != nil {
		if *p.FolderID == 0 {
			sets = append(sets, "folder_id = NULL")
		} else {
			ok, err := s.folderOwned(ctx, userID, *p.FolderID)
			if err != nil {
				return err
			}
			if !ok {
				return ErrNotFound
			}
			sets, args = append(sets, "folder_id = ?"), append(args, *p.FolderID)
		}
	}
	if p.Pinned != nil {
		sets, args = append(sets, "pinned = ?"), append(args, boolInt(*p.Pinned))
	}
	if p.ModelID != nil {
		sets, args = append(sets, "model_id = ?"), append(args, *p.ModelID)
	}
	if p.SystemPrompt != nil {
		sets, args = append(sets, "system_prompt = ?"), append(args, *p.SystemPrompt)
	}
	if p.ReasoningEffort != nil {
		sets, args = append(sets, "reasoning_effort = ?"), append(args, *p.ReasoningEffort)
	}
	if len(sets) == 0 {
		return nil
	}
	args = append(args, id, userID)
	res, err := s.DB.ExecContext(ctx, `UPDATE conversations SET `+strings.Join(sets, ", ")+` WHERE id = ? AND user_id = ?`, args...)
	return affected(res, err)
}

// SetTitleIfEmpty is used by automatic titling so it never overwrites a user's rename.
func (s *Store) SetTitleIfEmpty(ctx context.Context, id, title string) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE conversations SET title = ? WHERE id = ? AND title = ''`, title, id)
	return err
}

func (s *Store) TrashConversation(ctx context.Context, userID int64, id string) error {
	res, err := s.DB.ExecContext(ctx, `UPDATE conversations SET deleted_at = ? WHERE id = ? AND user_id = ? AND deleted_at IS NULL`, now(), id, userID)
	return affected(res, err)
}

func (s *Store) RestoreConversation(ctx context.Context, userID int64, id string) error {
	res, err := s.DB.ExecContext(ctx, `UPDATE conversations SET deleted_at = NULL WHERE id = ? AND user_id = ? AND deleted_at IS NOT NULL`, id, userID)
	return affected(res, err)
}

// --- messages ---

type ToolStep struct {
	Tool    string   `json:"tool"`  // web_search | fetch_url | summarize | skip_links (Input: how many)
	Input   string   `json:"input"` // query or URL
	Sources []Source `json:"sources,omitempty"`
	Error   string   `json:"error,omitempty"`
}

type Source struct {
	Title string `json:"title"`
	URL   string `json:"url"`
}

type Message struct {
	ID             string        `json:"id"`
	ConversationID string        `json:"conversation_id"`
	ParentID       *string       `json:"parent_id"`
	Role           string        `json:"role"`
	Content        string        `json:"content"`
	Reasoning      string        `json:"reasoning,omitempty"`
	ToolSteps      []ToolStep    `json:"tool_steps"`
	Status         string        `json:"status"`
	Error          string        `json:"error,omitempty"`
	Provider       string        `json:"provider,omitempty"` // whose model ModelName is
	ModelName      string        `json:"model_name,omitempty"`
	WebSearch      bool          `json:"web_search"`
	CreatedAt      int64         `json:"created_at"`
	Attachments    []*Attachment `json:"attachments"`
}

const msgCols = `id, conversation_id, parent_id, role, content, reasoning, tool_steps, status, error, provider, model_name, web_search, created_at`

func scanMsg(row interface{ Scan(...any) error }) (*Message, error) {
	var m Message
	var steps string
	err := row.Scan(&m.ID, &m.ConversationID, &m.ParentID, &m.Role, &m.Content, &m.Reasoning, &steps, &m.Status, &m.Error,
		&m.Provider, &m.ModelName, &m.WebSearch, &m.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	_ = json.Unmarshal([]byte(steps), &m.ToolSteps)
	if m.ToolSteps == nil {
		m.ToolSteps = []ToolStep{}
	}
	m.Attachments = []*Attachment{}
	return &m, nil
}

// ListMessages returns every message in the conversation tree, oldest first,
// with attachments filled in.
func (s *Store) ListMessages(ctx context.Context, convID string) ([]*Message, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+msgCols+` FROM messages WHERE conversation_id = ? ORDER BY created_at, rowid`, convID)
	if err != nil {
		return nil, err
	}
	var out []*Message
	byID := map[string]*Message{}
	for rows.Next() {
		m, err := scanMsg(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, m)
		byID[m.ID] = m
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	atts, err := s.attachmentsForConversation(ctx, convID)
	if err != nil {
		return nil, err
	}
	for _, a := range atts {
		if m := byID[a.MessageID]; m != nil {
			m.Attachments = append(m.Attachments, a)
		}
	}
	return out, nil
}

func (s *Store) GetMessage(ctx context.Context, id string) (*Message, error) {
	return scanMsg(s.DB.QueryRowContext(ctx, `SELECT `+msgCols+` FROM messages WHERE id = ?`, id))
}

// PathTo returns the messages from the root down to (and including) leafID.
func PathTo(all []*Message, leafID string) []*Message {
	byID := make(map[string]*Message, len(all))
	for _, m := range all {
		byID[m.ID] = m
	}
	var path []*Message
	for id := leafID; id != ""; {
		m := byID[id]
		if m == nil {
			break
		}
		path = append(path, m)
		if m.ParentID == nil {
			break
		}
		id = *m.ParentID
	}
	for i, j := 0, len(path)-1; i < j; i, j = i+1, j-1 {
		path[i], path[j] = path[j], path[i]
	}
	return path
}

// DeepestLeaf follows the most recent child from id down to a leaf.
func DeepestLeaf(all []*Message, id string) string {
	latest := map[string]*Message{}
	for _, m := range all { // all is ordered oldest first
		if m.ParentID != nil {
			latest[*m.ParentID] = m
		}
	}
	for {
		c := latest[id]
		if c == nil {
			return id
		}
		id = c.ID
	}
}

type NewTurn struct {
	ConversationID string
	UserID         int64
	ParentID       *string // nil for the first message
	Content        string
	AttachmentIDs  []string
	Provider       string
	ModelName      string
	WebSearch      bool
}

// CreateTurn inserts a user message plus a streaming assistant placeholder,
// links attachments, and moves the conversation's current leaf to the reply.
func (s *Store) CreateTurn(ctx context.Context, t NewTurn) (user, assistant *Message, err error) {
	userID, asstID := NewID(), NewID()
	ts := now()
	err = s.tx(ctx, func(tx *sql.Tx) error {
		if t.ParentID != nil {
			var role string
			err := tx.QueryRowContext(ctx, `SELECT role FROM messages WHERE id = ? AND conversation_id = ?`, *t.ParentID, t.ConversationID).Scan(&role)
			if errors.Is(err, sql.ErrNoRows) || (err == nil && role != "assistant") {
				return ErrNotFound
			}
			if err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO messages (id, conversation_id, parent_id, role, content, status, web_search, created_at)
			VALUES (?, ?, ?, 'user', ?, 'done', ?, ?)`, userID, t.ConversationID, t.ParentID, t.Content, boolInt(t.WebSearch), ts); err != nil {
			return err
		}
		for _, aid := range t.AttachmentIDs {
			res, err := tx.ExecContext(ctx, `UPDATE attachments SET message_id = ? WHERE id = ? AND user_id = ? AND message_id IS NULL`, userID, aid, t.UserID)
			if err := affected(res, err); err != nil {
				return errors.New("attachment not found or already used")
			}
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO messages (id, conversation_id, parent_id, role, status, provider, model_name, web_search, created_at)
			VALUES (?, ?, ?, 'assistant', 'streaming', ?, ?, ?, ?)`, asstID, t.ConversationID, userID, t.Provider, t.ModelName, boolInt(t.WebSearch), ts+1); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `UPDATE conversations SET current_leaf_id = ?, updated_at = ? WHERE id = ?`, asstID, ts, t.ConversationID)
		return err
	})
	if err != nil {
		return nil, nil, err
	}
	if user, err = s.GetMessage(ctx, userID); err != nil {
		return nil, nil, err
	}
	assistant, err = s.GetMessage(ctx, asstID)
	return user, assistant, err
}

// CreateRegeneration adds a new streaming assistant reply as a sibling of an existing one.
func (s *Store) CreateRegeneration(ctx context.Context, convID, userMsgID, provider, modelName string, webSearch bool) (*Message, error) {
	id, ts := NewID(), now()
	err := s.tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO messages (id, conversation_id, parent_id, role, status, provider, model_name, web_search, created_at)
			VALUES (?, ?, ?, 'assistant', 'streaming', ?, ?, ?, ?)`, id, convID, userMsgID, provider, modelName, boolInt(webSearch), ts); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `UPDATE conversations SET current_leaf_id = ?, updated_at = ? WHERE id = ?`, id, ts, convID)
		return err
	})
	if err != nil {
		return nil, err
	}
	return s.GetMessage(ctx, id)
}

// ForkConversation creates a separate conversation containing the branch
// from the root through messageID, with fresh message ids and parent links.
// The fork starts untitled so its first new prompt gets a title. Attachment
// rows are copied, sharing the same upload files.
func (s *Store) ForkConversation(ctx context.Context, userID int64, sourceID, messageID string) (*Conversation, error) {
	newConvID := NewID()
	t := now()
	err := s.tx(ctx, func(tx *sql.Tx) error {
		src, err := scanConv(tx.QueryRowContext(ctx, `SELECT `+convCols+` FROM conversations WHERE id = ? AND user_id = ?`, sourceID, userID))
		if err != nil {
			return err
		}
		rows, err := tx.QueryContext(ctx, `SELECT `+msgCols+` FROM messages WHERE conversation_id = ? ORDER BY created_at, rowid`, sourceID)
		if err != nil {
			return err
		}
		var all []*Message
		for rows.Next() {
			m, err := scanMsg(rows)
			if err != nil {
				rows.Close()
				return err
			}
			all = append(all, m)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		path := PathTo(all, messageID)
		if len(path) == 0 {
			return ErrNotFound
		}

		arows, err := tx.QueryContext(ctx, `SELECT `+attCols+` FROM attachments
			WHERE message_id IN (SELECT id FROM messages WHERE conversation_id = ?) ORDER BY created_at`, sourceID)
		if err != nil {
			return err
		}
		atts := map[string][]*Attachment{}
		for arows.Next() {
			a, err := scanAtt(arows)
			if err != nil {
				arows.Close()
				return err
			}
			atts[a.MessageID] = append(atts[a.MessageID], a)
		}
		arows.Close()
		if err := arows.Err(); err != nil {
			return err
		}

		if _, err := tx.ExecContext(ctx, `INSERT INTO conversations (id, user_id, folder_id, model_id, system_prompt, pinned, reasoning_effort, forked_from_id, forked_from_message_id, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, 0, ?, ?, ?, ?, ?)`, newConvID, userID, src.FolderID, src.ModelID, src.SystemPrompt, src.ReasoningEffort, sourceID, messageID, t, t); err != nil {
			return err
		}
		newIDs := map[string]string{}
		var leafID string
		for _, m := range path {
			mid := NewID()
			newIDs[m.ID] = mid
			var parentID *string
			if m.ParentID != nil {
				if pid, ok := newIDs[*m.ParentID]; ok {
					parentID = &pid
				}
			}
			steps, _ := json.Marshal(m.ToolSteps)
			if _, err := tx.ExecContext(ctx, `INSERT INTO messages
				(id, conversation_id, parent_id, role, content, reasoning, tool_steps, status, error, provider, model_name, web_search, created_at)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				mid, newConvID, parentID, m.Role, m.Content, m.Reasoning, string(steps), m.Status, m.Error, m.Provider, m.ModelName, boolInt(m.WebSearch), m.CreatedAt); err != nil {
				return err
			}
			for _, a := range atts[m.ID] {
				if _, err := tx.ExecContext(ctx, `INSERT INTO attachments
					(id, user_id, message_id, kind, filename, mime, size, path, extracted_text, created_at)
					VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
					NewID(), userID, mid, a.Kind, a.Filename, a.Mime, a.Size, a.Path, a.ExtractedText, a.CreatedAt); err != nil {
					return err
				}
			}
			leafID = mid
		}
		_, err = tx.ExecContext(ctx, `UPDATE conversations SET current_leaf_id = ? WHERE id = ?`, leafID, newConvID)
		return err
	})
	if err != nil {
		return nil, err
	}
	return s.GetConversation(ctx, userID, newConvID)
}

// ListForks returns the user's non-trashed conversations forked from sourceID,
// oldest first.
func (s *Store) ListForks(ctx context.Context, userID int64, sourceID string) ([]ForkLink, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id, title, COALESCE(forked_from_message_id, '') FROM conversations
		WHERE user_id = ? AND forked_from_id = ? AND deleted_at IS NULL ORDER BY created_at, rowid`, userID, sourceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ForkLink{}
	for rows.Next() {
		var f ForkLink
		if err := rows.Scan(&f.ConversationID, &f.Title, &f.MessageID); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

func (s *Store) SetCurrentLeaf(ctx context.Context, userID int64, convID, leafID string) error {
	res, err := s.DB.ExecContext(ctx, `UPDATE conversations SET current_leaf_id = ? WHERE id = ? AND user_id = ?
		AND EXISTS (SELECT 1 FROM messages WHERE id = ? AND conversation_id = ?)`, leafID, convID, userID, leafID, convID)
	return affected(res, err)
}

// SaveAssistantProgress persists a streaming reply.
func (s *Store) SaveAssistantProgress(ctx context.Context, id, content, reasoning string, steps []ToolStep) error {
	b, _ := json.Marshal(steps)
	_, err := s.DB.ExecContext(ctx, `UPDATE messages SET content = ?, reasoning = ?, tool_steps = ? WHERE id = ?`, content, reasoning, string(b), id)
	return err
}

func (s *Store) FinishAssistant(ctx context.Context, id, content, reasoning string, steps []ToolStep, status, errMsg string) error {
	b, _ := json.Marshal(steps)
	_, err := s.DB.ExecContext(ctx, `UPDATE messages SET content = ?, reasoning = ?, tool_steps = ?, status = ?, error = ? WHERE id = ?`,
		content, reasoning, string(b), status, errMsg, id)
	if err == nil {
		_, err = s.DB.ExecContext(ctx, `UPDATE conversations SET updated_at = ? WHERE id = (SELECT conversation_id FROM messages WHERE id = ?)`, now(), id)
	}
	return err
}

// MarkInterrupted flags replies left streaming by a crash or restart.
func (s *Store) MarkInterrupted(ctx context.Context) (int64, error) {
	res, err := s.DB.ExecContext(ctx, `UPDATE messages SET status = 'interrupted' WHERE status = 'streaming'`)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// --- search ---

type SearchHit struct {
	ConversationID string `json:"conversation_id"`
	Title          string `json:"title"`
	MessageID      string `json:"message_id,omitempty"`
	Snippet        string `json:"snippet"`
	UpdatedAt      int64  `json:"updated_at"`
}

// ftsQuery turns free text into a safe FTS5 query: each word becomes a quoted
// prefix term, so punctuation can't produce syntax errors.
func ftsQuery(q string) string {
	var terms []string
	for _, w := range strings.Fields(q) {
		w = strings.ReplaceAll(w, `"`, "")
		if w == "" {
			continue
		}
		terms = append(terms, `"`+w+`"*`)
	}
	return strings.Join(terms, " ")
}

// Search matches conversation titles and message text in the user's
// non-trashed conversations. Snippets mark matches with \x02 ... \x03.
func (s *Store) Search(ctx context.Context, userID int64, q string, limit int) ([]SearchHit, error) {
	out := []SearchHit{}
	fq := ftsQuery(q)
	if fq == "" {
		return out, nil
	}
	seen := map[string]bool{}
	like := "%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(strings.TrimSpace(q)) + "%"
	rows, err := s.DB.QueryContext(ctx, `SELECT id, title, updated_at FROM conversations
		WHERE user_id = ? AND deleted_at IS NULL AND title LIKE ? ESCAPE '\' ORDER BY updated_at DESC LIMIT ?`, userID, like, limit)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var h SearchHit
		if err := rows.Scan(&h.ConversationID, &h.Title, &h.UpdatedAt); err != nil {
			rows.Close()
			return nil, err
		}
		seen[h.ConversationID] = true
		out = append(out, h)
	}
	rows.Close()

	rows, err = s.DB.QueryContext(ctx, `SELECT c.id, c.title, c.updated_at, m.id,
			snippet(messages_fts, 0, char(2), char(3), '…', 16)
		FROM messages_fts
		JOIN messages m ON m.rowid = messages_fts.rowid
		JOIN conversations c ON c.id = m.conversation_id
		WHERE messages_fts MATCH ? AND c.user_id = ? AND c.deleted_at IS NULL
		ORDER BY bm25(messages_fts) LIMIT ?`, fq, userID, limit*3)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() && len(out) < limit {
		var h SearchHit
		if err := rows.Scan(&h.ConversationID, &h.Title, &h.UpdatedAt, &h.MessageID, &h.Snippet); err != nil {
			return nil, err
		}
		if seen[h.ConversationID] {
			continue // one hit per conversation keeps results scannable
		}
		seen[h.ConversationID] = true
		out = append(out, h)
	}
	return out, rows.Err()
}

// --- usage ---

type UsageRow struct {
	UserID           int64
	MessageID        *string
	Provider         string
	ModelName        string
	Kind             string
	PromptTokens     int
	CompletionTokens int
	CostCents        float64
}

func (s *Store) RecordUsage(ctx context.Context, u UsageRow) error {
	_, err := s.DB.ExecContext(ctx, `INSERT INTO usage (user_id, message_id, provider, model_name, kind, prompt_tokens, completion_tokens, cost_cents, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`, u.UserID, u.MessageID, u.Provider, u.ModelName, u.Kind, u.PromptTokens, u.CompletionTokens, u.CostCents, now())
	return err
}

type UsageSummary struct {
	UserID           int64   `json:"user_id"`
	Username         string  `json:"username"`
	Provider         string  `json:"provider"`
	ProviderName     string  `json:"provider_name"` // filled in by the caller
	ModelName        string  `json:"model_name"`
	Live             bool    `json:"live"` // Live Wire's, rather than chats'
	Requests         int     `json:"requests"`
	PromptTokens     int64   `json:"prompt_tokens"`
	CompletionTokens int64   `json:"completion_tokens"`
	CostCents        float64 `json:"cost_cents"`
}

// UsageBetween aggregates usage per user, provider and model in [from, to)
// (unix ms), with Live Wire's apart from chats'.
func (s *Store) UsageBetween(ctx context.Context, from, to int64) ([]UsageSummary, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT u.user_id, us.username, u.provider, u.model_name, u.kind = 'live' AS live, COUNT(*), SUM(u.prompt_tokens), SUM(u.completion_tokens), SUM(u.cost_cents)
		FROM usage u JOIN users us ON us.id = u.user_id
		WHERE u.created_at >= ? AND u.created_at < ?
		GROUP BY u.user_id, u.provider, u.model_name, live ORDER BY us.username, SUM(u.cost_cents) DESC`, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []UsageSummary{}
	for rows.Next() {
		var r UsageSummary
		if err := rows.Scan(&r.UserID, &r.Username, &r.Provider, &r.ModelName, &r.Live, &r.Requests, &r.PromptTokens, &r.CompletionTokens, &r.CostCents); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// Summary condenses a chat's older messages; see migrations/005_summaries.sql.
type Summary struct {
	ID               int64  `json:"id"`
	ThroughMessageID string `json:"through_message_id"`
	Content          string `json:"content"`
	ModelName        string `json:"model_name"`
	CreatedAt        int64  `json:"created_at"`
}

// ListSummaries returns a conversation's summaries, oldest first.
func (s *Store) ListSummaries(ctx context.Context, convID string) ([]*Summary, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id, through_message_id, content, model_name, created_at
		FROM summaries WHERE conversation_id = ? ORDER BY id`, convID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Summary{}
	for rows.Next() {
		var x Summary
		if err := rows.Scan(&x.ID, &x.ThroughMessageID, &x.Content, &x.ModelName, &x.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, &x)
	}
	return out, rows.Err()
}

func (s *Store) SaveSummary(ctx context.Context, convID, throughID, content, model string) (*Summary, error) {
	x := &Summary{ThroughMessageID: throughID, Content: content, ModelName: model, CreatedAt: now()}
	res, err := s.DB.ExecContext(ctx, `INSERT INTO summaries (conversation_id, through_message_id, content, model_name, created_at)
		VALUES (?, ?, ?, ?, ?)`, convID, throughID, content, model, x.CreatedAt)
	if err != nil {
		return nil, err
	}
	x.ID, _ = res.LastInsertId()
	return x, nil
}
