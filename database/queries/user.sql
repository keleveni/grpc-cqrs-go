-- name: CreateUser :exec
INSERT INTO users (id, name, email)
VALUES ($1, $2, $3);

-- name: ExistsUser :one
SELECT EXISTS (SELECT 1 FROM users WHERE id = $1);
