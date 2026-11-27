package domain

import "time"

// ListPermissionOwner — псевдоправо для владельца в DTO и доменной модели.
// В entity_shares такое значение не хранится.
const ListPermissionOwner = "owner"

// List — список с отметками, хранящийся в реестре сущностей.
type List struct {
	ID               string
	OwnerID          string
	OwnerEmail       string
	OwnerDisplayName string
	Title            string
	IsOwner          bool
	Permission       string
	CanEdit          bool
	ItemsTotal       int
	ItemsChecked     int
	RecipientsCount  int
	CreatedAt        time.Time
	UpdatedAt        time.Time
}

// ListItem — пункт списка.
type ListItem struct {
	ID        string
	ListID    string
	Text      string
	IsChecked bool
	Position  int64
	CreatedAt time.Time
	UpdatedAt time.Time
}

// ListRecipient — получатель доступа к списку.
type ListRecipient struct {
	UserID      string
	Email       string
	DisplayName string
	Permission  string
	GrantedAt   time.Time
}

// ListView — список вместе с пунктами и, для владельца, получателями.
type ListView struct {
	List       List
	Items      []ListItem
	Recipients []ListRecipient
}

// ListItemInput описывает пункт при создании списка.
type ListItemInput struct {
	Text      string
	IsChecked bool
}

// ListItemPatch содержит поля пункта, которые разрешено изменить.
// nil означает «поле не передано и менять его не нужно».
type ListItemPatch struct {
	Text      *string
	IsChecked *bool
}
