-- Новые виды работ. Цены потом можно менять на странице «Цены».
INSERT INTO services (code, name, unit_price) VALUES
    ('casting',            'Литьё',                       800),
    ('ceramics',           'Керамика',                    1500),
    ('sintering',          'Спекание',                    1200),
    ('titanium_bar_large', 'Титановая балка большая',     45000),
    ('titanium_bar_small', 'Титановая балка маленькая',   25000)
ON CONFLICT (code) DO NOTHING;
