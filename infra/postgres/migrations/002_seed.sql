-- Seed users
INSERT INTO users (id, name, email) VALUES
    ('00000000-0000-0000-0000-000000000001', 'Alice',   'alice@example.com'),
    ('00000000-0000-0000-0000-000000000002', 'Bob',     'bob@example.com'),
    ('00000000-0000-0000-0000-000000000003', 'Charlie', 'charlie@example.com'),
    ('00000000-0000-0000-0000-000000000004', 'Diana',   'diana@example.com'),
    ('00000000-0000-0000-0000-000000000005', 'Eve',     'eve@example.com')
ON CONFLICT DO NOTHING;

-- Seed products
INSERT INTO products (id, name, price, stock) VALUES
    ('00000000-0000-0000-0001-000000000001', 'Laptop Pro',    999.99,  50),
    ('00000000-0000-0000-0001-000000000002', 'Wireless Mouse', 29.99, 200),
    ('00000000-0000-0000-0001-000000000003', 'USB-C Hub',      49.99, 150),
    ('00000000-0000-0000-0001-000000000004', 'Mechanical KB',  89.99, 100),
    ('00000000-0000-0000-0001-000000000005', 'Monitor 4K',    499.99,  30)
ON CONFLICT DO NOTHING;
