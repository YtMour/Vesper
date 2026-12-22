// vesper-agent: Vesper node agent. One binary, two modes (ADR-0011):
// serve (low-privilege main process) and root-serve (root Helper).
// ADR-0003/0012: three SQLite databases (vesper/task/metrics).
module github.com/vesper/vesper/backend/agent

go 1.26.0

replace github.com/vesper/vesper/api/gen => ../../api/gen
