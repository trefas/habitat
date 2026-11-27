package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"habitat/internal/domain"
)

type fakeListService struct {
	title      string
	items      []domain.ListItemInput
	recipients []string
	itemText   string
	itemCheck  bool
	patch      domain.ListItemPatch
	revoked    string
	shared     []string
	archived   bool
	err        error
}

func (f *fakeListService) view() *domain.ListView {
	return &domain.ListView{
		List: domain.List{
			ID:               testUserID,
			OwnerID:          testUserID,
			OwnerEmail:       "user@example.com",
			OwnerDisplayName: "User",
			Title:            "Покупки",
			IsOwner:          true,
			CanEdit:          true,
			Permission:       domain.ListPermissionOwner,
			ItemsTotal:       1,
			CreatedAt:        time.Now(),
			UpdatedAt:        time.Now(),
		},
		Items: []domain.ListItem{{
			ID: testUserID, ListID: testUserID, Text: "Хлеб", CreatedAt: time.Now(), UpdatedAt: time.Now(),
		}},
		Recipients: []domain.ListRecipient{{
			UserID: testUserID, Email: "user@example.com", DisplayName: "User",
			Permission: domain.PermissionWrite, GrantedAt: time.Now(),
		}},
	}
}

func (f *fakeListService) Create(_ context.Context, _, title string, items []domain.ListItemInput,
	recipients []string) (*domain.ListView, error) {
	f.title, f.items, f.recipients = title, items, recipients
	return f.view(), f.err
}

func (f *fakeListService) List(_ context.Context, _ string, _, _ int) ([]domain.List, int, error) {
	if f.err != nil {
		return nil, 0, f.err
	}
	return []domain.List{{ID: testUserID, Title: "Покупки", ItemsTotal: 1, CreatedAt: time.Now(),
		UpdatedAt: time.Now()}}, 1, nil
}

func (f *fakeListService) Get(_ context.Context, _, _ string) (*domain.ListView, error) {
	return f.view(), f.err
}

func (f *fakeListService) Update(_ context.Context, _, _, title string) (*domain.ListView, error) {
	f.title = title
	return f.view(), f.err
}

func (f *fakeListService) Archive(_ context.Context, _, _ string) error {
	f.archived = true
	return f.err
}

func (f *fakeListService) AddItem(_ context.Context, _, _, text string, isChecked bool) (*domain.ListView, error) {
	f.itemText, f.itemCheck = text, isChecked
	return f.view(), f.err
}

func (f *fakeListService) UpdateItem(_ context.Context, _, _, _ string,
	patch domain.ListItemPatch) (*domain.ListView, error) {
	f.patch = patch
	return f.view(), f.err
}

func (f *fakeListService) DeleteItem(_ context.Context, _, _, itemID string) (*domain.ListView, error) {
	f.revoked = itemID
	return f.view(), f.err
}

func (f *fakeListService) Share(_ context.Context, _, _ string, refs []string) ([]domain.ListRecipient, error) {
	f.shared = refs
	return []domain.ListRecipient{{
		UserID: testUserID, Email: "user@example.com", DisplayName: "User",
		Permission: domain.PermissionWrite, GrantedAt: time.Now(),
	}}, f.err
}

func (f *fakeListService) Revoke(_ context.Context, _, _, granteeID string) error {
	f.revoked = granteeID
	return f.err
}

func TestCreateListHandler(t *testing.T) {
	svc := &fakeListService{}
	rec := httptest.NewRecorder()
	req := withClaims(httptest.NewRequest(http.MethodPost, "/api/v1/lists", strings.NewReader(
		`{"title":"Покупки","items":[{"text":"Хлеб","is_checked":true}],"recipients":["alice@example.com"]}`)))

	CreateListHandler(svc)(rec, req)

	require.Equal(t, http.StatusCreated, rec.Code)
	require.Equal(t, "Покупки", svc.title)
	require.Equal(t, []domain.ListItemInput{{Text: "Хлеб", IsChecked: true}}, svc.items)
	require.Equal(t, []string{"alice@example.com"}, svc.recipients)
	require.Contains(t, rec.Body.String(), `"can_edit":true`)
}

func TestListListsHandler_InvalidLimit(t *testing.T) {
	svc := &fakeListService{}
	rec := httptest.NewRecorder()
	req := withClaims(httptest.NewRequest(http.MethodGet, "/api/v1/lists?limit=abc", nil))

	ListListsHandler(svc)(rec, req)

	require.Equal(t, http.StatusBadRequest, rec.Code)
}

func TestAddListItemHandler(t *testing.T) {
	svc := &fakeListService{}
	rec := httptest.NewRecorder()
	req := withClaims(httptest.NewRequest(http.MethodPost, "/api/v1/lists/"+testUserID+"/items",
		strings.NewReader(`{"text":"Молоко","is_checked":true}`)))
	req.SetPathValue("id", testUserID)

	AddListItemHandler(svc)(rec, req)

	require.Equal(t, http.StatusCreated, rec.Code)
	require.Equal(t, "Молоко", svc.itemText)
	require.True(t, svc.itemCheck)
}

func TestUpdateListItemHandler_ParsesCheckbox(t *testing.T) {
	svc := &fakeListService{}
	rec := httptest.NewRecorder()
	req := withClaims(httptest.NewRequest(http.MethodPatch,
		"/api/v1/lists/"+testUserID+"/items/"+testUserID, strings.NewReader(`{"is_checked":false}`)))
	req.SetPathValue("id", testUserID)
	req.SetPathValue("itemID", testUserID)

	UpdateListItemHandler(svc)(rec, req)

	require.Equal(t, http.StatusOK, rec.Code)
	require.NotNil(t, svc.patch.IsChecked)
	require.False(t, *svc.patch.IsChecked)
	require.Nil(t, svc.patch.Text)
}

func TestShareListHandler(t *testing.T) {
	svc := &fakeListService{}
	rec := httptest.NewRecorder()
	req := withClaims(httptest.NewRequest(http.MethodPost, "/api/v1/lists/"+testUserID+"/shares",
		strings.NewReader(`{"recipients":["alice@example.com"]}`)))
	req.SetPathValue("id", testUserID)

	ShareListHandler(svc)(rec, req)

	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, []string{"alice@example.com"}, svc.shared)
	require.Contains(t, rec.Body.String(), `"permission":"write"`)
}

func TestRevokeListShareHandler(t *testing.T) {
	svc := &fakeListService{}
	rec := httptest.NewRecorder()
	req := withClaims(httptest.NewRequest(http.MethodDelete,
		"/api/v1/lists/"+testUserID+"/shares/"+testUserID, nil))
	req.SetPathValue("id", testUserID)
	req.SetPathValue("granteeID", testUserID)

	RevokeListShareHandler(svc)(rec, req)

	require.Equal(t, http.StatusNoContent, rec.Code)
	require.Equal(t, testUserID, svc.revoked)
}

func TestDeleteListHandler_Forbidden(t *testing.T) {
	svc := &fakeListService{err: domain.ErrForbidden}
	rec := httptest.NewRecorder()
	req := withClaims(httptest.NewRequest(http.MethodDelete, "/api/v1/lists/"+testUserID, nil))
	req.SetPathValue("id", testUserID)

	DeleteListHandler(svc)(rec, req)

	require.Equal(t, http.StatusForbidden, rec.Code)
	require.True(t, svc.archived)
}
