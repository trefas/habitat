package postgres

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"habitat/internal/domain"
)

func listRecipient(u *domain.User, permission string) domain.ListRecipient {
	return domain.ListRecipient{
		UserID:      u.ID,
		Email:       u.Email,
		DisplayName: u.DisplayName,
		Permission:  permission,
	}
}

func TestListFlow(t *testing.T) {
	store := setupTestDB(t)
	ctx := t.Context()

	owner := createTestUser(t, store, "list-owner@test.local", "Владелец")
	alice := createTestUser(t, store, "list-alice@test.local", "Алиса")
	bob := createTestUser(t, store, "list-bob@test.local", "Боб")
	dave := createTestUser(t, store, "list-dave@test.local", "Дейв")

	list, err := store.CreateList(ctx, owner.ID, "Покупки",
		[]domain.ListItemInput{{Text: "Хлеб"}, {Text: "Молоко", IsChecked: true}},
		[]domain.ListRecipient{listRecipient(alice, domain.PermissionWrite)})
	require.NoError(t, err)
	require.NotEmpty(t, list.ID)
	require.Equal(t, "Покупки", list.Title)
	require.True(t, list.IsOwner)
	require.Equal(t, 2, list.ItemsTotal)
	require.Equal(t, 1, list.ItemsChecked)
	require.Equal(t, 1, list.RecipientsCount)

	// Владелец видит список, пункты и получателей.
	view, err := store.GetList(ctx, owner.ID, list.ID)
	require.NoError(t, err)
	require.True(t, view.IsOwner)
	require.True(t, view.CanEdit)
	require.Equal(t, domain.ListPermissionOwner, view.Permission)
	require.Equal(t, 2, view.ItemsTotal)
	require.Equal(t, 1, view.ItemsChecked)

	items, err := store.ListItems(ctx, owner.ID, list.ID)
	require.NoError(t, err)
	require.Len(t, items, 2)
	require.Equal(t, "Хлеб", items[0].Text)
	require.Equal(t, int64(0), items[0].Position)
	require.Equal(t, "Молоко", items[1].Text)
	require.True(t, items[1].IsChecked)

	recipients, err := store.ListListRecipients(ctx, owner.ID, list.ID)
	require.NoError(t, err)
	require.Len(t, recipients, 1)
	require.Equal(t, alice.ID, recipients[0].UserID)
	require.Equal(t, domain.PermissionWrite, recipients[0].Permission)

	// Получатель с правом write видит список и может редактировать пункты.
	granteeView, err := store.GetList(ctx, alice.ID, list.ID)
	require.NoError(t, err)
	require.False(t, granteeView.IsOwner)
	require.True(t, granteeView.CanEdit)
	require.Equal(t, domain.PermissionWrite, granteeView.Permission)

	granteeItems, err := store.ListItems(ctx, alice.ID, list.ID)
	require.NoError(t, err)
	require.Len(t, granteeItems, 2)

	// Получатель не видит список получателей.
	recipients, err = store.ListListRecipients(ctx, alice.ID, list.ID)
	require.NoError(t, err)
	require.Empty(t, recipients)

	require.NoError(t, store.AddListItem(ctx, alice.ID, list.ID, "Сыр", false))
	items, err = store.ListItems(ctx, alice.ID, list.ID)
	require.NoError(t, err)
	require.Len(t, items, 3)
	require.Equal(t, int64(2), items[2].Position)

	newText := "Хлеб бородинский"
	checked := false
	require.NoError(t, store.UpdateListItem(ctx, alice.ID, list.ID, items[0].ID,
		domain.ListItemPatch{Text: &newText, IsChecked: &checked}))

	items, err = store.ListItems(ctx, alice.ID, list.ID)
	require.NoError(t, err)
	require.Equal(t, "Хлеб бородинский", items[0].Text)
	require.False(t, items[0].IsChecked)

	require.NoError(t, store.DeleteListItem(ctx, alice.ID, list.ID, items[2].ID))
	items, err = store.ListItems(ctx, alice.ID, list.ID)
	require.NoError(t, err)
	require.Len(t, items, 2)

	// Уведомление о выдаче доступа содержит тип и превью списка.
	notifs, total, err := store.ListNotifications(ctx, alice.ID, true, 10, 0)
	require.NoError(t, err)
	require.Equal(t, 1, total)
	require.Len(t, notifs, 1)
	require.Equal(t, domain.NotificationShareReceived, notifs[0].Kind)
	require.NotNil(t, notifs[0].EntityID)
	require.Equal(t, list.ID, *notifs[0].EntityID)
	var payload map[string]any
	require.NoError(t, json.Unmarshal(notifs[0].Payload, &payload))
	require.Equal(t, domain.EntityTypeList, payload["entity_type"])
	require.Equal(t, "Покупки", payload["text_preview"])

	// Посторонний не видит список и не может его менять.
	_, err = store.GetList(ctx, dave.ID, list.ID)
	require.ErrorIs(t, err, domain.ErrNotFound)
	require.ErrorIs(t, store.AddListItem(ctx, dave.ID, list.ID, "Чужое", false), domain.ErrNotFound)
	require.ErrorIs(t, store.UpdateListItem(ctx, dave.ID, list.ID, items[0].ID,
		domain.ListItemPatch{Text: &newText}), domain.ErrNotFound)
	require.ErrorIs(t, store.DeleteListItem(ctx, dave.ID, list.ID, items[0].ID), domain.ErrNotFound)

	// Добавление получателя и дедупликация.
	require.NoError(t, store.AddListRecipients(ctx, owner.ID, list.ID,
		[]domain.ListRecipient{listRecipient(bob, domain.PermissionWrite)}))
	require.NoError(t, store.AddListRecipients(ctx, owner.ID, list.ID,
		[]domain.ListRecipient{listRecipient(bob, domain.PermissionWrite)}))

	recipients, err = store.ListListRecipients(ctx, owner.ID, list.ID)
	require.NoError(t, err)
	require.Len(t, recipients, 2)

	_, err = store.GetList(ctx, bob.ID, list.ID)
	require.NoError(t, err)
	_, total, err = store.ListNotifications(ctx, bob.ID, true, 10, 0)
	require.NoError(t, err)
	require.Equal(t, 1, total, "повторная выдача не должна дублировать уведомление")

	// Отзыв доступа.
	require.NoError(t, store.RevokeListShare(ctx, owner.ID, list.ID, alice.ID))

	_, err = store.GetList(ctx, alice.ID, list.ID)
	require.ErrorIs(t, err, domain.ErrNotFound)

	notifs, total, err = store.ListNotifications(ctx, alice.ID, true, 10, 0)
	require.NoError(t, err)
	require.Equal(t, 2, total, "share_received + share_revoked")

	var revoked *domain.Notification
	for i := range notifs {
		if notifs[i].Kind == domain.NotificationShareRevoked {
			revoked = &notifs[i]
		}
	}
	require.NotNil(t, revoked)
	var revokePayload map[string]any
	require.NoError(t, json.Unmarshal(revoked.Payload, &revokePayload))
	require.Equal(t, domain.EntityTypeList, revokePayload["entity_type"])
	require.Equal(t, "Покупки", revokePayload["text_preview"])

	// Списки в общем перечне.
	ownerLists, total, err := store.ListLists(ctx, owner.ID, 10, 0)
	require.NoError(t, err)
	require.Equal(t, 1, total)
	require.Len(t, ownerLists, 1)

	bobLists, total, err := store.ListLists(ctx, bob.ID, 10, 0)
	require.NoError(t, err)
	require.Equal(t, 1, total)
	require.Len(t, bobLists, 1)

	daveLists, total, err := store.ListLists(ctx, dave.ID, 10, 0)
	require.NoError(t, err)
	require.Zero(t, total)
	require.Empty(t, daveLists)

	// Архивирование доступно только владельцу.
	require.ErrorIs(t, store.ArchiveList(ctx, bob.ID, list.ID), domain.ErrNotFound)
	require.NoError(t, store.ArchiveList(ctx, owner.ID, list.ID))

	_, err = store.GetList(ctx, owner.ID, list.ID)
	require.ErrorIs(t, err, domain.ErrNotFound)
	_, err = store.GetList(ctx, bob.ID, list.ID)
	require.ErrorIs(t, err, domain.ErrNotFound)
}

func TestListItemsRejectForeignEntityType(t *testing.T) {
	store := setupTestDB(t)
	ctx := t.Context()

	owner := createTestUser(t, store, "list-type@test.local", "Владелец")
	_, err := store.pool.Exec(ctx,
		`INSERT INTO entity_types (code, title) VALUES ('note', 'Заметка') ON CONFLICT (code) DO NOTHING`)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = store.pool.Exec(t.Context(), `DELETE FROM entity_types WHERE code = 'note'`)
	})

	var entityID string
	err = store.pool.QueryRow(ctx, `
		INSERT INTO entities (type_code, owner_id) VALUES ('note', $1::uuid)
		RETURNING id::text`, owner.ID).Scan(&entityID)
	require.NoError(t, err)

	_, err = store.pool.Exec(ctx,
		`INSERT INTO list_items (entity_id, text) VALUES ($1::uuid, 'oops')`, entityID)
	require.Error(t, err, "list_items должен принимать только entities.type_code = 'list'")
}
