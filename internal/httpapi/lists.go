package httpapi

import (
	"context"
	"net/http"
	"time"

	"habitat/internal/domain"
)

// ListService описывает сценарии работы со списками.
type ListService interface {
	Create(ctx context.Context, ownerID, title string, items []domain.ListItemInput,
		recipientRefs []string) (*domain.ListView, error)
	List(ctx context.Context, userID string, limit, offset int) ([]domain.List, int, error)
	Get(ctx context.Context, userID, listID string) (*domain.ListView, error)
	Update(ctx context.Context, userID, listID, title string) (*domain.ListView, error)
	Archive(ctx context.Context, userID, listID string) error
	AddItem(ctx context.Context, userID, listID, text string, isChecked bool) (*domain.ListView, error)
	UpdateItem(ctx context.Context, userID, listID, itemID string,
		patch domain.ListItemPatch) (*domain.ListView, error)
	DeleteItem(ctx context.Context, userID, listID, itemID string) (*domain.ListView, error)
	Share(ctx context.Context, userID, listID string, recipientRefs []string) ([]domain.ListRecipient, error)
	Revoke(ctx context.Context, userID, listID, granteeID string) error
}

type listItemDTO struct {
	ID        string    `json:"id"`
	Text      string    `json:"text"`
	IsChecked bool      `json:"is_checked"`
	Position  int64     `json:"position"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

type listRecipientDTO struct {
	UserID      string    `json:"user_id"`
	Email       string    `json:"email"`
	DisplayName string    `json:"display_name"`
	Permission  string    `json:"permission"`
	GrantedAt   time.Time `json:"granted_at"`
}

type listDTO struct {
	ID              string             `json:"id"`
	Title           string             `json:"title"`
	Owner           personDTO          `json:"owner"`
	IsOwner         bool               `json:"is_owner"`
	CanEdit         bool               `json:"can_edit"`
	Permission      string             `json:"permission"`
	ItemsTotal      int                `json:"items_total"`
	ItemsChecked    int                `json:"items_checked"`
	RecipientsCount int                `json:"recipients_count"`
	Items           []listItemDTO      `json:"items,omitempty"`
	Recipients      []listRecipientDTO `json:"recipients,omitempty"`
	CreatedAt       time.Time          `json:"created_at"`
	UpdatedAt       time.Time          `json:"updated_at"`
}

func newListDTO(view *domain.ListView) listDTO {
	l := view.List
	dto := listDTO{
		ID:    l.ID,
		Title: l.Title,
		Owner: personDTO{
			ID:          l.OwnerID,
			Email:       l.OwnerEmail,
			DisplayName: l.OwnerDisplayName,
		},
		IsOwner:         l.IsOwner,
		CanEdit:         l.CanEdit,
		Permission:      l.Permission,
		ItemsTotal:      l.ItemsTotal,
		ItemsChecked:    l.ItemsChecked,
		RecipientsCount: l.RecipientsCount,
		CreatedAt:       l.CreatedAt,
		UpdatedAt:       l.UpdatedAt,
	}

	if view.Items != nil {
		dto.Items = make([]listItemDTO, 0, len(view.Items))
		for _, item := range view.Items {
			dto.Items = append(dto.Items, listItemDTO{
				ID:        item.ID,
				Text:      item.Text,
				IsChecked: item.IsChecked,
				Position:  item.Position,
				CreatedAt: item.CreatedAt,
				UpdatedAt: item.UpdatedAt,
			})
		}
	}

	if view.Recipients != nil {
		dto.Recipients = make([]listRecipientDTO, 0, len(view.Recipients))
		for _, r := range view.Recipients {
			dto.Recipients = append(dto.Recipients, listRecipientDTO{
				UserID:      r.UserID,
				Email:       r.Email,
				DisplayName: r.DisplayName,
				Permission:  r.Permission,
				GrantedAt:   r.GrantedAt,
			})
		}
	}
	return dto
}

func newRecipientDTOs(recipients []domain.ListRecipient) []listRecipientDTO {
	items := make([]listRecipientDTO, 0, len(recipients))
	for _, r := range recipients {
		items = append(items, listRecipientDTO{
			UserID:      r.UserID,
			Email:       r.Email,
			DisplayName: r.DisplayName,
			Permission:  r.Permission,
			GrantedAt:   r.GrantedAt,
		})
	}
	return items
}

// CreateListHandler создаёт список с пунктами и, при необходимости, получателями.
func CreateListHandler(svc ListService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		claims, ok := GetClaims(r.Context())
		if !ok {
			writeError(w, http.StatusUnauthorized, "invalid_token", "Токен не найден")
			return
		}

		var req struct {
			Title string `json:"title"`
			Items []struct {
				Text      string `json:"text"`
				IsChecked bool   `json:"is_checked"`
			} `json:"items"`
			Recipients []string `json:"recipients"`
		}
		if !decodeJSON(w, r, &req) {
			return
		}

		items := make([]domain.ListItemInput, 0, len(req.Items))
		for _, item := range req.Items {
			items = append(items, domain.ListItemInput{Text: item.Text, IsChecked: item.IsChecked})
		}

		view, err := svc.Create(r.Context(), claims.Subject, req.Title, items, req.Recipients)
		if err != nil {
			mapDomainError(w, err)
			return
		}
		writeJSON(w, http.StatusCreated, newListDTO(view))
	}
}

// ListListsHandler возвращает доступные пользователю списки.
func ListListsHandler(svc ListService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		claims, ok := GetClaims(r.Context())
		if !ok {
			writeError(w, http.StatusUnauthorized, "invalid_token", "Токен не найден")
			return
		}

		limit, err := queryInt(r, "limit")
		if err != nil {
			writeError(w, http.StatusBadRequest, "validation_error", err.Error())
			return
		}
		offset, err := queryInt(r, "offset")
		if err != nil {
			writeError(w, http.StatusBadRequest, "validation_error", err.Error())
			return
		}

		list, total, err := svc.List(r.Context(), claims.Subject, limit, offset)
		if err != nil {
			mapDomainError(w, err)
			return
		}

		items := make([]listDTO, 0, len(list))
		for i := range list {
			items = append(items, newListDTO(&domain.ListView{List: list[i]}))
		}

		effectiveLimit := limit
		if effectiveLimit == 0 {
			effectiveLimit = defaultPageLimit
		}

		writeJSON(w, http.StatusOK, map[string]any{
			"items":  items,
			"total":  total,
			"limit":  effectiveLimit,
			"offset": offset,
		})
	}
}

// GetListHandler возвращает список с пунктами.
func GetListHandler(svc ListService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		claims, ok := GetClaims(r.Context())
		if !ok {
			writeError(w, http.StatusUnauthorized, "invalid_token", "Токен не найден")
			return
		}

		view, err := svc.Get(r.Context(), claims.Subject, r.PathValue("id"))
		if err != nil {
			mapDomainError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, newListDTO(view))
	}
}

// UpdateListHandler меняет название списка.
func UpdateListHandler(svc ListService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		claims, ok := GetClaims(r.Context())
		if !ok {
			writeError(w, http.StatusUnauthorized, "invalid_token", "Токен не найден")
			return
		}

		var req struct {
			Title string `json:"title"`
		}
		if !decodeJSON(w, r, &req) {
			return
		}

		view, err := svc.Update(r.Context(), claims.Subject, r.PathValue("id"), req.Title)
		if err != nil {
			mapDomainError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, newListDTO(view))
	}
}

// DeleteListHandler архивирует список.
func DeleteListHandler(svc ListService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		claims, ok := GetClaims(r.Context())
		if !ok {
			writeError(w, http.StatusUnauthorized, "invalid_token", "Токен не найден")
			return
		}

		if err := svc.Archive(r.Context(), claims.Subject, r.PathValue("id")); err != nil {
			mapDomainError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// AddListItemHandler добавляет пункт в список.
func AddListItemHandler(svc ListService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		claims, ok := GetClaims(r.Context())
		if !ok {
			writeError(w, http.StatusUnauthorized, "invalid_token", "Токен не найден")
			return
		}

		var req struct {
			Text      string `json:"text"`
			IsChecked bool   `json:"is_checked"`
		}
		if !decodeJSON(w, r, &req) {
			return
		}

		view, err := svc.AddItem(r.Context(), claims.Subject, r.PathValue("id"), req.Text, req.IsChecked)
		if err != nil {
			mapDomainError(w, err)
			return
		}
		writeJSON(w, http.StatusCreated, newListDTO(view))
	}
}

// UpdateListItemHandler меняет текст и/или отметку пункта.
func UpdateListItemHandler(svc ListService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		claims, ok := GetClaims(r.Context())
		if !ok {
			writeError(w, http.StatusUnauthorized, "invalid_token", "Токен не найден")
			return
		}

		var req struct {
			Text      *string `json:"text"`
			IsChecked *bool   `json:"is_checked"`
		}
		if !decodeJSON(w, r, &req) {
			return
		}

		view, err := svc.UpdateItem(r.Context(), claims.Subject, r.PathValue("id"),
			r.PathValue("itemID"), domain.ListItemPatch{Text: req.Text, IsChecked: req.IsChecked})
		if err != nil {
			mapDomainError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, newListDTO(view))
	}
}

// DeleteListItemHandler удаляет пункт списка.
func DeleteListItemHandler(svc ListService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		claims, ok := GetClaims(r.Context())
		if !ok {
			writeError(w, http.StatusUnauthorized, "invalid_token", "Токен не найден")
			return
		}

		view, err := svc.DeleteItem(r.Context(), claims.Subject, r.PathValue("id"),
			r.PathValue("itemID"))
		if err != nil {
			mapDomainError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, newListDTO(view))
	}
}

// ShareListHandler добавляет получателей к своему списку.
func ShareListHandler(svc ListService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		claims, ok := GetClaims(r.Context())
		if !ok {
			writeError(w, http.StatusUnauthorized, "invalid_token", "Токен не найден")
			return
		}

		var req struct {
			Recipients []string `json:"recipients"`
		}
		if !decodeJSON(w, r, &req) {
			return
		}

		recipients, err := svc.Share(r.Context(), claims.Subject, r.PathValue("id"), req.Recipients)
		if err != nil {
			mapDomainError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"items": newRecipientDTOs(recipients)})
	}
}

// RevokeListShareHandler отзывает доступ получателя к списку.
func RevokeListShareHandler(svc ListService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		claims, ok := GetClaims(r.Context())
		if !ok {
			writeError(w, http.StatusUnauthorized, "invalid_token", "Токен не найден")
			return
		}

		err := svc.Revoke(r.Context(), claims.Subject, r.PathValue("id"), r.PathValue("granteeID"))
		if err != nil {
			mapDomainError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}
