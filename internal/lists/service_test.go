package lists

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"habitat/internal/domain"
)

const (
	ownerID   = "11111111-1111-1111-1111-111111111111"
	aliceID   = "22222222-2222-2222-2222-222222222222"
	bobID     = "33333333-3333-3333-3333-333333333333"
	blockedID = "44444444-4444-4444-4444-444444444444"
	daveID    = "55555555-5555-5555-5555-555555555555"
	listID    = "bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb"
)

type fakeStorage struct {
	users      map[string]domain.User
	lists      map[string]domain.List
	items      map[string][]domain.ListItem
	recipients map[string][]domain.ListRecipient
	nextItem   int
}

func newFakeStorage() *fakeStorage {
	return &fakeStorage{
		users: map[string]domain.User{
			ownerID:   {ID: ownerID, Email: "owner@example.com", DisplayName: "Owner", Role: domain.RoleUser, Status: domain.StatusActive},
			aliceID:   {ID: aliceID, Email: "alice@example.com", DisplayName: "Alice", Role: domain.RoleUser, Status: domain.StatusActive},
			bobID:     {ID: bobID, Email: "bob@example.com", DisplayName: "Bob", Role: domain.RoleUser, Status: domain.StatusActive},
			blockedID: {ID: blockedID, Email: "blocked@example.com", DisplayName: "Blocked", Role: domain.RoleUser, Status: domain.StatusBlocked},
			daveID:    {ID: daveID, Email: "dave@example.com", DisplayName: "Dave", Role: domain.RoleUser, Status: domain.StatusActive},
		},
		lists:      map[string]domain.List{},
		items:      map[string][]domain.ListItem{},
		recipients: map[string][]domain.ListRecipient{},
	}
}

func (f *fakeStorage) UserByID(_ context.Context, id string) (*domain.User, error) {
	u, ok := f.users[id]
	if !ok || u.DeletedAt != nil {
		return nil, domain.ErrNotFound
	}
	return &u, nil
}

func (f *fakeStorage) UserByEmail(_ context.Context, email string) (*domain.User, error) {
	for _, u := range f.users {
		if u.Email == email && u.DeletedAt == nil {
			return &u, nil
		}
	}
	return nil, domain.ErrNotFound
}

func (f *fakeStorage) CreateList(_ context.Context, ownerID, title string,
	items []domain.ListItemInput, recipients []domain.ListRecipient) (*domain.List, error) {

	now := time.Now()
	l := domain.List{
		ID:              listID,
		OwnerID:         ownerID,
		Title:           title,
		IsOwner:         true,
		Permission:      domain.ListPermissionOwner,
		CanEdit:         true,
		ItemsTotal:      len(items),
		RecipientsCount: len(recipients),
		CreatedAt:       now,
		UpdatedAt:       now,
	}
	f.lists[listID] = l
	f.items[listID] = nil
	for _, item := range items {
		f.appendItem(listID, ownerID, item.Text, item.IsChecked)
	}
	for i := range recipients {
		recipients[i].GrantedAt = now
	}
	f.recipients[listID] = append([]domain.ListRecipient(nil), recipients...)
	return &l, nil
}

func (f *fakeStorage) ListLists(_ context.Context, userID string, _, _ int) ([]domain.List, int, error) {
	out := make([]domain.List, 0, len(f.lists))
	for _, l := range f.lists {
		if decorated, ok := f.decorate(l, userID); ok {
			out = append(out, decorated)
		}
	}
	return out, len(out), nil
}

func (f *fakeStorage) GetList(_ context.Context, userID, id string) (*domain.List, error) {
	l, ok := f.lists[id]
	if !ok {
		return nil, domain.ErrNotFound
	}
	decorated, ok := f.decorate(l, userID)
	if !ok {
		return nil, domain.ErrNotFound
	}
	return &decorated, nil
}

func (f *fakeStorage) ListItems(_ context.Context, userID, id string) ([]domain.ListItem, error) {
	if _, ok := f.decorate(f.lists[id], userID); !ok {
		return nil, domain.ErrNotFound
	}
	return append([]domain.ListItem(nil), f.items[id]...), nil
}

func (f *fakeStorage) ListListRecipients(_ context.Context, ownerID, id string) ([]domain.ListRecipient, error) {
	l, ok := f.lists[id]
	if !ok || l.OwnerID != ownerID {
		return []domain.ListRecipient{}, nil
	}
	return append([]domain.ListRecipient(nil), f.recipients[id]...), nil
}

func (f *fakeStorage) UpdateListTitle(_ context.Context, userID, id, title string) error {
	l, ok := f.lists[id]
	if !ok {
		return domain.ErrNotFound
	}
	decorated, ok := f.decorate(l, userID)
	if !ok || !decorated.CanEdit {
		return domain.ErrNotFound
	}
	l.Title = title
	l.UpdatedAt = time.Now()
	f.lists[id] = l
	return nil
}

func (f *fakeStorage) ArchiveList(_ context.Context, ownerID, id string) error {
	l, ok := f.lists[id]
	if !ok || l.OwnerID != ownerID {
		return domain.ErrNotFound
	}
	delete(f.lists, id)
	return nil
}

func (f *fakeStorage) AddListItem(_ context.Context, userID, id, text string, isChecked bool) error {
	if !f.canEdit(id, userID) {
		return domain.ErrNotFound
	}
	f.appendItem(id, userID, text, isChecked)
	return nil
}

func (f *fakeStorage) UpdateListItem(_ context.Context, userID, id, itemID string,
	patch domain.ListItemPatch) error {

	if !f.canEdit(id, userID) {
		return domain.ErrNotFound
	}
	for i := range f.items[id] {
		if f.items[id][i].ID != itemID {
			continue
		}
		if patch.Text != nil {
			f.items[id][i].Text = *patch.Text
		}
		if patch.IsChecked != nil {
			f.items[id][i].IsChecked = *patch.IsChecked
		}
		f.items[id][i].UpdatedAt = time.Now()
		return nil
	}
	return domain.ErrNotFound
}

func (f *fakeStorage) DeleteListItem(_ context.Context, userID, id, itemID string) error {
	if !f.canEdit(id, userID) {
		return domain.ErrNotFound
	}
	items := f.items[id]
	for i := range items {
		if items[i].ID == itemID {
			f.items[id] = append(items[:i], items[i+1:]...)
			return nil
		}
	}
	return domain.ErrNotFound
}

func (f *fakeStorage) AddListRecipients(_ context.Context, ownerID, id string,
	recipients []domain.ListRecipient) error {

	l, ok := f.lists[id]
	if !ok || l.OwnerID != ownerID {
		return domain.ErrNotFound
	}
	now := time.Now()
	for i := range recipients {
		recipients[i].GrantedAt = now
	}
	f.recipients[id] = append(f.recipients[id], recipients...)
	return nil
}

func (f *fakeStorage) RevokeListShare(_ context.Context, ownerID, id, granteeID string) error {
	l, ok := f.lists[id]
	if !ok || l.OwnerID != ownerID {
		return domain.ErrNotFound
	}
	list := f.recipients[id]
	for i := range list {
		if list[i].UserID == granteeID {
			f.recipients[id] = append(list[:i], list[i+1:]...)
			return nil
		}
	}
	return domain.ErrNotFound
}

func (f *fakeStorage) appendItem(listID, userID, text string, isChecked bool) {
	f.nextItem++
	now := time.Now()
	f.items[listID] = append(f.items[listID], domain.ListItem{
		ID:        fmt.Sprintf("cccccccc-cccc-cccc-cccc-%012x", f.nextItem),
		ListID:    listID,
		Text:      text,
		IsChecked: isChecked,
		Position:  int64(len(f.items[listID])),
		CreatedAt: now,
		UpdatedAt: now,
	})
}

func (f *fakeStorage) decorate(l domain.List, userID string) (domain.List, bool) {
	items := f.items[l.ID]
	l.ItemsTotal = len(items)
	l.ItemsChecked = 0
	for _, item := range items {
		if item.IsChecked {
			l.ItemsChecked++
		}
	}
	l.RecipientsCount = len(f.recipients[l.ID])

	if l.OwnerID == userID {
		l.IsOwner = true
		l.Permission = domain.ListPermissionOwner
		l.CanEdit = true
		return l, true
	}
	for _, r := range f.recipients[l.ID] {
		if r.UserID == userID {
			l.IsOwner = false
			l.Permission = r.Permission
			l.CanEdit = r.Permission == domain.PermissionWrite
			return l, true
		}
	}
	return l, false
}

func (f *fakeStorage) canEdit(listID, userID string) bool {
	l, ok := f.lists[listID]
	if !ok {
		return false
	}
	decorated, ok := f.decorate(l, userID)
	return ok && decorated.CanEdit
}

func TestCreate_ValidatesAndDeduplicates(t *testing.T) {
	store := newFakeStorage()
	svc := NewService(store)
	ctx := t.Context()

	_, err := svc.Create(ctx, ownerID, "   ", nil, nil)
	require.ErrorIs(t, err, domain.ErrValidation)

	_, err = svc.Create(ctx, ownerID, "Покупки", []domain.ListItemInput{{Text: "  "}}, nil)
	require.ErrorIs(t, err, domain.ErrValidation)

	_, err = svc.Create(ctx, ownerID, "Покупки", nil, []string{"owner@example.com"})
	require.ErrorIs(t, err, domain.ErrValidation)

	_, err = svc.Create(ctx, ownerID, "Покупки", nil, []string{"nobody@example.com"})
	require.ErrorIs(t, err, domain.ErrValidation)

	_, err = svc.Create(ctx, ownerID, "Покупки", nil, []string{"blocked@example.com"})
	require.ErrorIs(t, err, domain.ErrValidation)

	view, err := svc.Create(ctx, ownerID, "  Покупки  ",
		[]domain.ListItemInput{{Text: " Хлеб "}, {Text: "Молоко", IsChecked: true}},
		[]string{"alice@example.com", "ALICE@example.com", aliceID, bobID})
	require.NoError(t, err)

	require.Equal(t, "Покупки", view.List.Title)
	require.True(t, view.List.IsOwner)
	require.True(t, view.List.CanEdit)
	require.Equal(t, domain.ListPermissionOwner, view.List.Permission)
	require.Equal(t, 2, view.List.ItemsTotal)
	require.Equal(t, 1, view.List.ItemsChecked)
	require.Equal(t, 2, view.List.RecipientsCount)
	require.Len(t, view.Items, 2)
	require.Equal(t, "Хлеб", view.Items[0].Text)
	require.True(t, view.Items[1].IsChecked)
	require.Len(t, view.Recipients, 2)
	for _, r := range view.Recipients {
		require.Equal(t, domain.PermissionWrite, r.Permission)
	}
}

func TestGetAndEdit_WriteGranteeCanEdit_ReadGranteeCannot(t *testing.T) {
	store := newFakeStorage()
	svc := NewService(store)
	ctx := t.Context()

	_, err := svc.Create(ctx, ownerID, "Инвентарь",
		[]domain.ListItemInput{{Text: "Палатка"}}, []string{aliceID})
	require.NoError(t, err)

	view, err := svc.Get(ctx, aliceID, listID)
	require.NoError(t, err)
	require.True(t, view.List.CanEdit)
	require.Equal(t, domain.PermissionWrite, view.List.Permission)
	require.Nil(t, view.Recipients, "получатель не должен видеть список получателей")
	require.Len(t, view.Items, 1)

	view, err = svc.Update(ctx, aliceID, listID, "Инвентарь 2026")
	require.NoError(t, err)
	require.Equal(t, "Инвентарь 2026", view.List.Title)

	view, err = svc.AddItem(ctx, aliceID, listID, "Спальник", false)
	require.NoError(t, err)
	require.Len(t, view.Items, 2)

	itemID := view.Items[1].ID
	checked := true
	view, err = svc.UpdateItem(ctx, aliceID, listID, itemID, domain.ListItemPatch{IsChecked: &checked})
	require.NoError(t, err)
	require.True(t, view.Items[1].IsChecked)

	view, err = svc.DeleteItem(ctx, aliceID, listID, itemID)
	require.NoError(t, err)
	require.Len(t, view.Items, 1)

	// Понижаем право получателя до read и проверяем запрет на изменения.
	store.recipients[listID] = []domain.ListRecipient{
		{UserID: aliceID, Email: "alice@example.com", DisplayName: "Alice",
			Permission: domain.PermissionRead, GrantedAt: time.Now()},
	}

	view, err = svc.Get(ctx, aliceID, listID)
	require.NoError(t, err)
	require.False(t, view.List.CanEdit)
	require.Equal(t, domain.PermissionRead, view.List.Permission)

	_, err = svc.Update(ctx, aliceID, listID, "Нельзя")
	require.ErrorIs(t, err, domain.ErrForbidden)
	_, err = svc.AddItem(ctx, aliceID, listID, "Нельзя", false)
	require.ErrorIs(t, err, domain.ErrForbidden)
	_, err = svc.UpdateItem(ctx, aliceID, listID, view.Items[0].ID, domain.ListItemPatch{IsChecked: &checked})
	require.ErrorIs(t, err, domain.ErrForbidden)
	_, err = svc.DeleteItem(ctx, aliceID, listID, view.Items[0].ID)
	require.ErrorIs(t, err, domain.ErrForbidden)

	// Посторонний не видит список.
	_, err = svc.Get(ctx, daveID, listID)
	require.ErrorIs(t, err, domain.ErrNotFound)
}

func TestShareRevokeAndArchive_OnlyOwner(t *testing.T) {
	store := newFakeStorage()
	svc := NewService(store)
	ctx := t.Context()

	_, err := svc.Create(ctx, ownerID, "Покупки", nil, []string{aliceID})
	require.NoError(t, err)

	_, err = svc.Share(ctx, aliceID, listID, []string{bobID})
	require.ErrorIs(t, err, domain.ErrForbidden)

	recipients, err := svc.Share(ctx, ownerID, listID, []string{bobID, bobID})
	require.NoError(t, err)
	require.Len(t, recipients, 2)

	require.ErrorIs(t, svc.Revoke(ctx, aliceID, listID, aliceID), domain.ErrForbidden)
	require.NoError(t, svc.Revoke(ctx, ownerID, listID, aliceID))

	_, err = svc.Get(ctx, aliceID, listID)
	require.ErrorIs(t, err, domain.ErrNotFound)

	require.ErrorIs(t, svc.Archive(ctx, bobID, listID), domain.ErrForbidden)
	require.NoError(t, svc.Archive(ctx, ownerID, listID))

	_, err = svc.Get(ctx, ownerID, listID)
	require.ErrorIs(t, err, domain.ErrNotFound)
	_, err = svc.Get(ctx, bobID, listID)
	require.ErrorIs(t, err, domain.ErrNotFound)
}

func TestUpdateItem_RequiresPatchAndValidIDs(t *testing.T) {
	store := newFakeStorage()
	svc := NewService(store)
	ctx := t.Context()

	view, err := svc.Create(ctx, ownerID, "Список", []domain.ListItemInput{{Text: "Пункт"}}, nil)
	require.NoError(t, err)
	require.Len(t, view.Items, 1)

	_, err = svc.Get(ctx, ownerID, "not-a-uuid")
	require.ErrorIs(t, err, domain.ErrValidation)

	_, err = svc.UpdateItem(ctx, ownerID, listID, "not-a-uuid", domain.ListItemPatch{})
	require.ErrorIs(t, err, domain.ErrValidation)

	_, err = svc.UpdateItem(ctx, ownerID, listID, view.Items[0].ID, domain.ListItemPatch{})
	require.ErrorIs(t, err, domain.ErrValidation)
}

func TestList_ValidatesPagination(t *testing.T) {
	svc := NewService(newFakeStorage())

	_, _, err := svc.List(t.Context(), aliceID, MaxLimit+1, 0)
	require.ErrorIs(t, err, domain.ErrValidation)

	_, _, err = svc.List(t.Context(), aliceID, 10, -1)
	require.ErrorIs(t, err, domain.ErrValidation)

	list, total, err := svc.List(t.Context(), aliceID, 0, 0)
	require.NoError(t, err)
	require.Empty(t, list)
	require.Zero(t, total)
}
