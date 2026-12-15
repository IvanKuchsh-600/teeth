-- Ссылка на адрес кабинета в 2ГИС (или другой карте): курьер открывает её, чтобы посмотреть, куда ехать.
ALTER TABLE technicians ADD COLUMN map_url TEXT NOT NULL DEFAULT '';
