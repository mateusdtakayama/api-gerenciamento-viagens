-- +goose Up
-- Dados de exemplo. Terminais conforme a tabela do desafio.
-- Motorista 12345 e veículo 40512 são os usados nos exemplos do enunciado.

INSERT INTO garages (code, name) VALUES
    ('GAR01', 'Garagem Brasília'),
    ('GAR02', 'Garagem Cuiabá');

INSERT INTO terminals (code, city, timezone) VALUES
    ('BSB', 'Brasília',    'America/Sao_Paulo'),
    ('GYN', 'Goiânia',     'America/Sao_Paulo'),
    ('FOR', 'Fortaleza',   'America/Fortaleza'),
    ('CBA', 'Cuiabá',      'America/Cuiaba'),
    ('PVH', 'Porto Velho', 'America/Porto_Velho'),
    ('MAO', 'Manaus',      'America/Manaus');

INSERT INTO drivers (registration, name, garage_code) VALUES
    ('12345',    'João da Silva',     'GAR01'),
    ('23456',    'Maria Oliveira',    'GAR01'),
    ('87654321', 'Carlos Souza',      'GAR01'),
    ('34567',    'Ana Pereira',       'GAR02'),
    ('45678',    'Pedro Santos',      'GAR02'),
    ('11223344', 'Luciana Rodrigues', 'GAR02');

INSERT INTO vehicles (prefix, garage_code) VALUES
    ('40512',  'GAR01'),
    ('40513',  'GAR01'),
    ('A1B2C3', 'GAR01'),
    ('50601',  'GAR02'),
    ('50602',  'GAR02'),
    ('50603',  'GAR02');

-- +goose Down
DELETE FROM vehicles  WHERE garage_code IN ('GAR01', 'GAR02');
DELETE FROM drivers   WHERE garage_code IN ('GAR01', 'GAR02');
DELETE FROM terminals WHERE code IN ('BSB', 'GYN', 'FOR', 'CBA', 'PVH', 'MAO');
DELETE FROM garages   WHERE code IN ('GAR01', 'GAR02');
