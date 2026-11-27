package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"

	"habitat/internal/domain"
)

// listAccessWhere ограничивает выборку списками, доступными пользователю $1.
const listAccessWhere = `
	e.type_code = 'list'
	AND e.is_archived = FALSE
	AND (
		e.owner_id = $1::uuid
		OR EXISTS (
			SELECT 1 FROM entity_shares s
			WHERE s.entity_id = e.id
			  AND s.grantee_id = $1::uuid
			  AND s.mode = 'direct'
			  AND s.revoked_at IS NULL
			  AND (s.expires_at IS NULL OR s.expires_at > now())
		)
	)`

// listWriteWhere дополнительно требует право write для получателя.
const listWriteWhere = `
	e.type_code = 'list'
	AND e.is_archived = FALSE
	AND (
		e.owner_id = $1::uuid
		OR EXISTS (
			SELECT 1 FROM entity_shares s
			WHERE s.entity_id = e.id
			  AND s.grantee_id = $1::uuid
			  AND s.mode = 'direct'
			  AND s.permission = 'write'
			  AND s.revoked_at IS NULL
			  AND (s.expires_at IS NULL OR s.expires_at > now())
		)
	)`

const listSelect = `
	SELECT e.id::text, e.owner_id::text, u.email, u.display_name, e.title,
	       (e.owner_id = $1::uuid) AS is_owner,
	       CASE WHEN e.owner_id = $1::uuid THEN 'owner'
	            ELSE COALESCE((
	                SELECT s.permission FROM entity_shares s
	                WHERE s.entity_id = e.id
	                  AND s.grantee_id = $1::uuid
	                  AND s.mode = 'direct'
	                  AND s.revoked_at IS NULL
	                  AND (s.expires_at IS NULL OR s.expires_at > now())
	                ORDER BY (s.permission = 'write') DESC, s.granted_at DESC
	                LIMIT 1
	            ), 'read')
	       END AS permission,
	       (SELECT count(*)::int FROM list_items li WHERE li.entity_id = e.id) AS items_total,
	       (SELECT count(*)::int FROM list_items li WHERE li.entity_id = e.id AND li.is_checked) AS items_checked,
	       CASE WHEN e.owner_id = $1::uuid THEN (
	           SELECT count(*)::int FROM entity_shares s
	           WHERE s.entity_id = e.id AND s.mode = 'direct' AND s.revoked_at IS NULL
	             AND (s.expires_at IS NULL OR s.expires_at > now())
	       ) ELSE 0 END AS recipients_count,
	       e.created_at, e.updated_at
	FROM entities e
	JOIN users u ON u.id = e.owner_id`

func scanList(row pgx.Row, l *domain.List) error {
	if err := row.Scan(&l.ID, &l.OwnerID, &l.OwnerEmail, &l.OwnerDisplayName, &l.Title,
		&l.IsOwner, &l.Permission, &l.ItemsTotal, &l.ItemsChecked, &l.RecipientsCount,
		&l.CreatedAt, &l.UpdatedAt); err != nil {
		return err
	}
	l.CanEdit = l.IsOwner || l.Permission == domain.PermissionWrite
	return nil
}

// CreateList создаёт список, его пункты, доступы и уведомления получателям.
func (s *Storage) CreateList(ctx context.Context, ownerID, title string,
	items []domain.ListItemInput, recipients []domain.ListRecipient) (*domain.List, error) {

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	var list domain.List
	err = tx.QueryRow(ctx, `
		INSERT INTO entities (type_code, owner_id, title)
		VALUES ('list', $1::uuid, $2)
		RETURNING id::text, title, created_at, updated_at`,
		ownerID, title).Scan(&list.ID, &list.Title, &list.CreatedAt, &list.UpdatedAt)
	if err != nil {
		return nil, err
	}

	if _, err := tx.Exec(ctx,
		`INSERT INTO lists (entity_id) VALUES ($1::uuid)`, list.ID); err != nil {
		return nil, err
	}

	checked := 0
	for i, item := range items {
		if item.IsChecked {
			checked++
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO list_items (entity_id, text, is_checked, position, created_by)
			VALUES ($1::uuid, $2, $3, $4, $5::uuid)`,
			list.ID, item.Text, item.IsChecked, i, ownerID); err != nil {
			return nil, err
		}
	}

	payload := listPayload(title)
	for _, r := range recipients {
		var shareID string
		if err := tx.QueryRow(ctx, `
			INSERT INTO entity_shares (entity_id, grantor_id, grantee_id, mode, permission)
			VALUES ($1::uuid, $2::uuid, $3::uuid, 'direct', 'write')
			RETURNING id::text`, list.ID, ownerID, r.UserID).Scan(&shareID); err != nil {
			return nil, err
		}

		if _, err := tx.Exec(ctx, `
			INSERT INTO notifications (user_id, kind, entity_id, share_id, actor_id, payload)
			VALUES ($1::uuid, $2, $3::uuid, $4::uuid, $5::uuid, $6::jsonb)`,
			r.UserID, domain.NotificationShareReceived, list.ID, shareID, ownerID, payload); err != nil {
			return nil, err
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}

	list.OwnerID = ownerID
	list.IsOwner = true
	list.Permission = domain.ListPermissionOwner
	list.CanEdit = true
	list.ItemsTotal = len(items)
	list.ItemsChecked = checked
	list.RecipientsCount = len(recipients)
	return &list, nil
}

// ListLists возвращает доступные пользователю списки и общее количество.
func (s *Storage) ListLists(ctx context.Context, userID string,
	limit, offset int) ([]domain.List, int, error) {

	var total int
	if err := s.pool.QueryRow(ctx,
		`SELECT count(*)::int FROM entities e WHERE `+listAccessWhere,
		userID).Scan(&total); err != nil {
		return nil, 0, err
	}

	q := listSelect + `
		WHERE ` + listAccessWhere + `
		ORDER BY e.updated_at DESC, e.id
		LIMIT $2 OFFSET $3`

	rows, err := s.pool.Query(ctx, q, userID, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	list := make([]domain.List, 0, limit)
	for rows.Next() {
		var l domain.List
		if err := scanList(rows, &l); err != nil {
			return nil, 0, err
		}
		list = append(list, l)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	return list, total, nil
}

// GetList возвращает список, доступный пользователю.
func (s *Storage) GetList(ctx context.Context, userID, id string) (*domain.List, error) {
	q := listSelect + `
		WHERE e.id = $2::uuid
		  AND ` + listAccessWhere

	var l domain.List
	if err := scanList(s.pool.QueryRow(ctx, q, userID, id), &l); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, domain.ErrNotFound
		}
		return nil, err
	}
	return &l, nil
}

// ListItems возвращает пункты списка в заданном порядке.
func (s *Storage) ListItems(ctx context.Context, userID, listID string) ([]domain.ListItem, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT li.id::text, li.entity_id::text, li.text, li.is_checked, li.position,
		       li.created_at, li.updated_at
		FROM list_items li
		JOIN entities e ON e.id = li.entity_id
		WHERE li.entity_id = $2::uuid
		  AND `+listAccessWhere+`
		ORDER BY li.position, li.created_at, li.id`, userID, listID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := make([]domain.ListItem, 0)
	for rows.Next() {
		var item domain.ListItem
		if err := rows.Scan(&item.ID, &item.ListID, &item.Text, &item.IsChecked,
			&item.Position, &item.CreatedAt, &item.UpdatedAt); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

// ListListRecipients возвращает получателей доступа к списку.
// Метод доступен только владельцу.
func (s *Storage) ListListRecipients(ctx context.Context, ownerID, listID string) ([]domain.ListRecipient, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT u.id::text, u.email, u.display_name, sh.permission, sh.granted_at
		FROM entity_shares sh
		JOIN users u ON u.id = sh.grantee_id
		WHERE sh.entity_id = $1::uuid
		  AND sh.mode = 'direct'
		  AND sh.revoked_at IS NULL
		  AND (sh.expires_at IS NULL OR sh.expires_at > now())
		  AND EXISTS (
		      SELECT 1 FROM entities e
		      WHERE e.id = $1::uuid
		        AND e.owner_id = $2::uuid
		        AND e.type_code = 'list'
		  )
		ORDER BY sh.granted_at, u.email`, listID, ownerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	list := make([]domain.ListRecipient, 0)
	for rows.Next() {
		var r domain.ListRecipient
		if err := rows.Scan(&r.UserID, &r.Email, &r.DisplayName, &r.Permission,
			&r.GrantedAt); err != nil {
			return nil, err
		}
		list = append(list, r)
	}
	return list, rows.Err()
}

// UpdateListTitle меняет название списка.
func (s *Storage) UpdateListTitle(ctx context.Context, userID, listID, title string) error {
	tag, err := s.pool.Exec(ctx, `
		UPDATE entities e
		SET title = $3, version = version + 1
		WHERE e.id = $2::uuid
		  AND `+listWriteWhere, userID, listID, title)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrNotFound
	}
	return nil
}

// ArchiveList мягко архивирует список. Доступно только владельцу.
func (s *Storage) ArchiveList(ctx context.Context, ownerID, listID string) error {
	tag, err := s.pool.Exec(ctx, `
		UPDATE entities
		SET is_archived = TRUE, version = version + 1
		WHERE id = $2::uuid
		  AND owner_id = $1::uuid
		  AND type_code = 'list'
		  AND is_archived = FALSE`, ownerID, listID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrNotFound
	}
	return nil
}

// AddListItem добавляет пункт в конец списка.
func (s *Storage) AddListItem(ctx context.Context, userID, listID, text string, isChecked bool) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	var entityID string
	err = tx.QueryRow(ctx, `
		SELECT e.id::text
		FROM entities e
		WHERE e.id = $2::uuid
		  AND `+listWriteWhere+`
		FOR UPDATE`, userID, listID).Scan(&entityID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ErrNotFound
		}
		return err
	}

	var position int64
	if err := tx.QueryRow(ctx, `
		SELECT COALESCE(max(position) + 1, 0)
		FROM list_items
		WHERE entity_id = $1::uuid`, entityID).Scan(&position); err != nil {
		return err
	}

	if _, err := tx.Exec(ctx, `
		INSERT INTO list_items (entity_id, text, is_checked, position, created_by)
		VALUES ($1::uuid, $2, $3, $4, $5::uuid)`,
		entityID, text, isChecked, position, userID); err != nil {
		return err
	}

	if _, err := tx.Exec(ctx,
		`UPDATE entities SET version = version + 1 WHERE id = $1::uuid`, entityID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// UpdateListItem меняет текст и/или отметку пункта.
func (s *Storage) UpdateListItem(ctx context.Context, userID, listID, itemID string,
	patch domain.ListItemPatch) error {

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	tag, err := tx.Exec(ctx, `
		UPDATE list_items li
		SET text = COALESCE($4::text, li.text),
		    is_checked = COALESCE($5::boolean, li.is_checked)
		FROM entities e
		WHERE li.id = $3::uuid
		  AND li.entity_id = $2::uuid
		  AND e.id = li.entity_id
		  AND `+listWriteWhere, userID, listID, itemID, patch.Text, patch.IsChecked)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrNotFound
	}

	if _, err := tx.Exec(ctx,
		`UPDATE entities SET version = version + 1 WHERE id = $1::uuid`, listID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// DeleteListItem удаляет пункт списка.
func (s *Storage) DeleteListItem(ctx context.Context, userID, listID, itemID string) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	tag, err := tx.Exec(ctx, `
		DELETE FROM list_items li
		USING entities e
		WHERE li.id = $3::uuid
		  AND li.entity_id = $2::uuid
		  AND e.id = li.entity_id
		  AND `+listWriteWhere, userID, listID, itemID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrNotFound
	}

	if _, err := tx.Exec(ctx,
		`UPDATE entities SET version = version + 1 WHERE id = $1::uuid`, listID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// AddListRecipients добавляет получателей с правом write и уведомления для них.
func (s *Storage) AddListRecipients(ctx context.Context, ownerID, listID string,
	recipients []domain.ListRecipient) error {

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	var title string
	if err := tx.QueryRow(ctx, `
		SELECT e.title
		FROM entities e
		WHERE e.id = $1::uuid
		  AND e.owner_id = $2::uuid
		  AND e.type_code = 'list'
		  AND e.is_archived = FALSE`, listID, ownerID).Scan(&title); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ErrNotFound
		}
		return err
	}

	payload := listPayload(title)
	for _, r := range recipients {
		var shareID string
		err := tx.QueryRow(ctx, `
			INSERT INTO entity_shares (entity_id, grantor_id, grantee_id, mode, permission)
			VALUES ($1::uuid, $2::uuid, $3::uuid, 'direct', 'write')
			ON CONFLICT (entity_id, grantee_id) WHERE mode = 'direct' AND revoked_at IS NULL
			DO UPDATE SET permission = 'write'
			WHERE entity_shares.permission <> 'write'
			RETURNING id::text`, listID, ownerID, r.UserID).Scan(&shareID)
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}

		if _, err := tx.Exec(ctx, `
			INSERT INTO notifications (user_id, kind, entity_id, share_id, actor_id, payload)
			VALUES ($1::uuid, $2, $3::uuid, $4::uuid, $5::uuid, $6::jsonb)`,
			r.UserID, domain.NotificationShareReceived, listID, shareID, ownerID, payload); err != nil {
			return err
		}
	}

	return tx.Commit(ctx)
}

// RevokeListShare отзывает доступ получателя к списку и создаёт уведомление.
func (s *Storage) RevokeListShare(ctx context.Context, ownerID, listID, granteeID string) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	var shareID string
	var title string
	err = tx.QueryRow(ctx, `
		UPDATE entity_shares sh
		SET revoked_at = now()
		FROM entities e
		WHERE sh.entity_id = $1::uuid
		  AND sh.grantee_id = $2::uuid
		  AND sh.mode = 'direct'
		  AND sh.revoked_at IS NULL
		  AND e.id = sh.entity_id
		  AND e.owner_id = $3::uuid
		  AND e.type_code = 'list'
		RETURNING sh.id::text, e.title`, listID, granteeID, ownerID).Scan(&shareID, &title)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ErrNotFound
		}
		return err
	}

	if _, err := tx.Exec(ctx, `
		INSERT INTO notifications (user_id, kind, entity_id, share_id, actor_id, payload)
		VALUES ($1::uuid, $2, $3::uuid, $4::uuid, $5::uuid, $6::jsonb)`,
		granteeID, domain.NotificationShareRevoked, listID, shareID, ownerID, listPayload(title)); err != nil {
		return err
	}

	return tx.Commit(ctx)
}

func listPayload(title string) []byte {
	preview := strings.TrimSpace(title)
	if runes := []rune(preview); len(runes) > 120 {
		preview = string(runes[:120])
	}
	payload, _ := json.Marshal(map[string]any{
		"entity_type":  domain.EntityTypeList,
		"text_preview": preview,
	})
	return payload
}
