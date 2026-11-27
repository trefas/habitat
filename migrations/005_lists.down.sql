DROP TABLE IF EXISTS list_items;
DROP TABLE IF EXISTS lists;

-- Удаляем сущности списков, чтобы можно было убрать тип из справочника.
-- Связанные shares удаляются каскадом, notifications.entity_id становится NULL.
DELETE FROM entities WHERE type_code = 'list';
DELETE FROM entity_types WHERE code = 'list';
