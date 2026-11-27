// Package lists реализует сценарии работы со списками и их пунктами.
package lists

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"habitat/internal/domain"
)

const (
	DefaultLimit = 20
	MaxLimit     = 100

	maxTitleLength = 256
	maxItemLength  = 500
	maxItemsCount  = 1000
)

// Storage описывает операции БД, необходимые для списков.
type Storage interface {
	UserByID(ctx context.Context, id string) (*domain.User, error)
	UserByEmail(ctx context.Context, email string) (*domain.User, error)

	CreateList(ctx context.Context, ownerID, title string, items []domain.ListItemInput,
		recipients []domain.ListRecipient) (*domain.List, error)
	ListLists(ctx context.Context, userID string, limit, offset int) ([]domain.List, int, error)
	GetList(ctx context.Context, userID, id string) (*domain.List, error)
	ListItems(ctx context.Context, userID, listID string) ([]domain.ListItem, error)
	ListListRecipients(ctx context.Context, ownerID, listID string) ([]domain.ListRecipient, error)

	UpdateListTitle(ctx context.Context, userID, listID, title string) error
	ArchiveList(ctx context.Context, ownerID, listID string) error

	AddListItem(ctx context.Context, userID, listID, text string, isChecked bool) error
	UpdateListItem(ctx context.Context, userID, listID, itemID string, patch domain.ListItemPatch) error
	DeleteListItem(ctx context.Context, userID, listID, itemID string) error

	AddListRecipients(ctx context.Context, ownerID, listID string, recipients []domain.ListRecipient) error
	RevokeListShare(ctx context.Context, ownerID, listID, granteeID string) error
}

// Service реализует бизнес-логику списков.
type Service struct {
	store Storage
}

// NewService создаёт сервис списков.
func NewService(store Storage) *Service {
	return &Service{store: store}
}

// Create создаёт список, добавляет начальные пункты и выдаёт доступ
// перечисленным получателям с правом write.
func (s *Service) Create(ctx context.Context, ownerID, title string,
	items []domain.ListItemInput, recipientRefs []string) (*domain.ListView, error) {

	owner, err := s.store.UserByID(ctx, ownerID)
	if err != nil {
		return nil, err
	}
	if owner.Status != domain.StatusActive {
		return nil, domain.ErrUserBlocked
	}

	title, err = normalizeTitle(title)
	if err != nil {
		return nil, err
	}
	items, err = normalizeItems(items)
	if err != nil {
		return nil, err
	}

	recipients, err := s.resolveRecipients(ctx, ownerID, recipientRefs, nil)
	if err != nil {
		return nil, err
	}

	created, err := s.store.CreateList(ctx, ownerID, title, items, recipients)
	if err != nil {
		return nil, err
	}
	return s.Get(ctx, ownerID, created.ID)
}

// List возвращает списки, доступные пользователю.
func (s *Service) List(ctx context.Context, userID string, limit, offset int) ([]domain.List, int, error) {
	if limit == 0 {
		limit = DefaultLimit
	}
	if limit < 1 || limit > MaxLimit {
		return nil, 0, fmt.Errorf("%w: limit должен быть от 1 до %d", domain.ErrValidation, MaxLimit)
	}
	if offset < 0 {
		return nil, 0, fmt.Errorf("%w: offset не может быть отрицательным", domain.ErrValidation)
	}
	return s.store.ListLists(ctx, userID, limit, offset)
}

// Get возвращает список с пунктами. Владельцу дополнительно возвращается
// список получателей доступа.
func (s *Service) Get(ctx context.Context, userID, listID string) (*domain.ListView, error) {
	listID, err := normalizeID(listID, "списка")
	if err != nil {
		return nil, err
	}

	list, err := s.store.GetList(ctx, userID, listID)
	if err != nil {
		return nil, err
	}

	items, err := s.store.ListItems(ctx, userID, list.ID)
	if err != nil {
		return nil, err
	}

	view := &domain.ListView{List: *list, Items: items}
	if list.IsOwner {
		recipients, err := s.store.ListListRecipients(ctx, userID, list.ID)
		if err != nil {
			return nil, err
		}
		view.Recipients = recipients
	}
	return view, nil
}

// Update меняет название списка. Доступно владельцу и получателям с правом write.
func (s *Service) Update(ctx context.Context, userID, listID, title string) (*domain.ListView, error) {
	view, err := s.Get(ctx, userID, listID)
	if err != nil {
		return nil, err
	}
	if !view.List.CanEdit {
		return nil, domain.ErrForbidden
	}

	title, err = normalizeTitle(title)
	if err != nil {
		return nil, err
	}
	if err := s.store.UpdateListTitle(ctx, userID, view.List.ID, title); err != nil {
		return nil, err
	}
	return s.Get(ctx, userID, view.List.ID)
}

// Archive архивирует список. Доступно только владельцу.
func (s *Service) Archive(ctx context.Context, userID, listID string) error {
	view, err := s.Get(ctx, userID, listID)
	if err != nil {
		return err
	}
	if !view.List.IsOwner {
		return domain.ErrForbidden
	}
	return s.store.ArchiveList(ctx, userID, view.List.ID)
}

// AddItem добавляет пункт в список. Доступно владельцу и получателям с правом write.
func (s *Service) AddItem(ctx context.Context, userID, listID, text string, isChecked bool) (*domain.ListView, error) {
	view, err := s.Get(ctx, userID, listID)
	if err != nil {
		return nil, err
	}
	if !view.List.CanEdit {
		return nil, domain.ErrForbidden
	}

	text, err = normalizeItemText(text)
	if err != nil {
		return nil, err
	}
	if err := s.store.AddListItem(ctx, userID, view.List.ID, text, isChecked); err != nil {
		return nil, err
	}
	return s.Get(ctx, userID, view.List.ID)
}

// UpdateItem меняет текст и/или отметку пункта.
func (s *Service) UpdateItem(ctx context.Context, userID, listID, itemID string,
	patch domain.ListItemPatch) (*domain.ListView, error) {

	view, err := s.Get(ctx, userID, listID)
	if err != nil {
		return nil, err
	}
	if !view.List.CanEdit {
		return nil, domain.ErrForbidden
	}

	itemID, err = normalizeID(itemID, "пункта")
	if err != nil {
		return nil, err
	}
	patch, err = normalizeItemPatch(patch)
	if err != nil {
		return nil, err
	}
	if err := s.store.UpdateListItem(ctx, userID, view.List.ID, itemID, patch); err != nil {
		return nil, err
	}
	return s.Get(ctx, userID, view.List.ID)
}

// DeleteItem удаляет пункт списка.
func (s *Service) DeleteItem(ctx context.Context, userID, listID, itemID string) (*domain.ListView, error) {
	view, err := s.Get(ctx, userID, listID)
	if err != nil {
		return nil, err
	}
	if !view.List.CanEdit {
		return nil, domain.ErrForbidden
	}

	itemID, err = normalizeID(itemID, "пункта")
	if err != nil {
		return nil, err
	}
	if err := s.store.DeleteListItem(ctx, userID, view.List.ID, itemID); err != nil {
		return nil, err
	}
	return s.Get(ctx, userID, view.List.ID)
}

// Share добавляет получателей к своему списку и возвращает актуальный список.
func (s *Service) Share(ctx context.Context, userID, listID string,
	recipientRefs []string) ([]domain.ListRecipient, error) {

	view, err := s.Get(ctx, userID, listID)
	if err != nil {
		return nil, err
	}
	if !view.List.IsOwner {
		return nil, domain.ErrForbidden
	}

	existing := make(map[string]bool, len(view.Recipients))
	for _, r := range view.Recipients {
		existing[r.UserID] = true
	}

	recipients, err := s.resolveRecipients(ctx, userID, recipientRefs, existing)
	if err != nil {
		return nil, err
	}
	if len(recipients) > 0 {
		if err := s.store.AddListRecipients(ctx, userID, view.List.ID, recipients); err != nil {
			return nil, err
		}
	}
	return s.store.ListListRecipients(ctx, userID, view.List.ID)
}

// Revoke отзывает доступ получателя к списку. Доступно только владельцу.
func (s *Service) Revoke(ctx context.Context, userID, listID, granteeID string) error {
	view, err := s.Get(ctx, userID, listID)
	if err != nil {
		return err
	}
	if !view.List.IsOwner {
		return domain.ErrForbidden
	}

	granteeID, err = normalizeID(granteeID, "получателя")
	if err != nil {
		return err
	}
	return s.store.RevokeListShare(ctx, userID, view.List.ID, granteeID)
}

// resolveRecipients превращает email/UUID в активных пользователей,
// убирает дубликаты, самого владельца и уже существующих получателей.
func (s *Service) resolveRecipients(ctx context.Context, ownerID string, refs []string,
	existing map[string]bool) ([]domain.ListRecipient, error) {

	seen := make(map[string]bool, len(refs))
	out := make([]domain.ListRecipient, 0, len(refs))

	for _, ref := range refs {
		ref = strings.TrimSpace(ref)
		if ref == "" {
			continue
		}

		var (
			u   *domain.User
			err error
		)
		if domain.IsUUID(ref) {
			u, err = s.store.UserByID(ctx, strings.ToLower(ref))
		} else {
			u, err = s.store.UserByEmail(ctx, domain.NormalizeEmail(ref))
		}
		if err != nil {
			if errors.Is(err, domain.ErrNotFound) {
				return nil, fmt.Errorf("%w: получатель %q не найден", domain.ErrValidation, ref)
			}
			return nil, err
		}

		if u.ID == ownerID {
			return nil, fmt.Errorf("%w: нельзя поделиться списком с самим собой", domain.ErrValidation)
		}
		if u.Status != domain.StatusActive {
			return nil, fmt.Errorf("%w: получатель %q неактивен", domain.ErrValidation, ref)
		}
		if seen[u.ID] || (existing != nil && existing[u.ID]) {
			continue
		}
		seen[u.ID] = true

		out = append(out, domain.ListRecipient{
			UserID:      u.ID,
			Email:       u.Email,
			DisplayName: u.DisplayName,
			Permission:  domain.PermissionWrite,
		})
	}

	return out, nil
}

func normalizeID(raw, what string) (string, error) {
	id := strings.ToLower(strings.TrimSpace(raw))
	if !domain.IsUUID(id) {
		return "", fmt.Errorf("%w: некорректный идентификатор %s", domain.ErrValidation, what)
	}
	return id, nil
}

func normalizeTitle(title string) (string, error) {
	title = strings.TrimSpace(title)
	if n := utf8.RuneCountInString(title); n < 1 || n > maxTitleLength {
		return "", fmt.Errorf("%w: название списка должно быть от 1 до %d символов",
			domain.ErrValidation, maxTitleLength)
	}
	return title, nil
}

func normalizeItemText(text string) (string, error) {
	text = strings.TrimSpace(text)
	if n := utf8.RuneCountInString(text); n < 1 || n > maxItemLength {
		return "", fmt.Errorf("%w: текст пункта должен быть от 1 до %d символов",
			domain.ErrValidation, maxItemLength)
	}
	return text, nil
}

func normalizeItems(items []domain.ListItemInput) ([]domain.ListItemInput, error) {
	if len(items) > maxItemsCount {
		return nil, fmt.Errorf("%w: в списке не может быть больше %d пунктов",
			domain.ErrValidation, maxItemsCount)
	}

	out := make([]domain.ListItemInput, 0, len(items))
	for _, item := range items {
		text, err := normalizeItemText(item.Text)
		if err != nil {
			return nil, err
		}
		out = append(out, domain.ListItemInput{Text: text, IsChecked: item.IsChecked})
	}
	return out, nil
}

func normalizeItemPatch(patch domain.ListItemPatch) (domain.ListItemPatch, error) {
	if patch.Text == nil && patch.IsChecked == nil {
		return patch, fmt.Errorf("%w: нужно передать text или is_checked", domain.ErrValidation)
	}
	if patch.Text != nil {
		text, err := normalizeItemText(*patch.Text)
		if err != nil {
			return patch, err
		}
		patch.Text = &text
	}
	return patch, nil
}
