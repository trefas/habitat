-- 1. Новый тип сущности: список с отметками.
-- Списки используют тот же реестр entities, что и сообщения, поэтому
-- наследуют механизм entity_shares и таблицу notifications.
INSERT INTO entity_types (code, title) VALUES
    ('list', 'Список')
ON CONFLICT (code) DO NOTHING;

-- 2. Тело списка. Название хранится в entities.title, а типизированная
-- таблица нужна для составного FK и проверки type_code.
CREATE TABLE lists (
    entity_id uuid PRIMARY KEY,
    type_code varchar(32) NOT NULL DEFAULT 'list'
              CHECK (type_code = 'list'),

    CONSTRAINT lists_entity_fk
        FOREIGN KEY (entity_id, type_code)
        REFERENCES entities(id, type_code) ON DELETE CASCADE,

    CONSTRAINT lists_entity_type_uniq UNIQUE (entity_id, type_code)
);

-- 3. Пункты списка. position задаёт порядок; при добавлении новый пункт
-- получает position = max(position) + 1.
CREATE TABLE list_items (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    entity_id   uuid NOT NULL,
    type_code   varchar(32) NOT NULL DEFAULT 'list'
                CHECK (type_code = 'list'),
    text        text NOT NULL CHECK (char_length(text) BETWEEN 1 AND 500),
    is_checked  boolean NOT NULL DEFAULT false,
    position    bigint NOT NULL DEFAULT 0,
    created_by  uuid REFERENCES users(id) ON DELETE SET NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now(),

    CONSTRAINT list_items_entity_fk
        FOREIGN KEY (entity_id, type_code)
        REFERENCES lists(entity_id, type_code) ON DELETE CASCADE
);

CREATE INDEX list_items_entity_position_idx
    ON list_items(entity_id, position, created_at);

CREATE TRIGGER list_items_set_updated_at
    BEFORE UPDATE ON list_items
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();
