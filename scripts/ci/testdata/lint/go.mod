module github.com/vavallee/tallyfin

go 1.26.0

require github.com/jackc/pgx/v5 v5.0.0

replace github.com/jackc/pgx/v5 => ./fakepgx

require github.com/go-chi/chi/v5 v5.0.0

replace github.com/go-chi/chi/v5 => ./fakechi

require github.com/coder/websocket v1.0.0

replace github.com/coder/websocket => ./fakewebsocket
