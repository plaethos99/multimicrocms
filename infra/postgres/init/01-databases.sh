#!/bin/sh
# Database-per-service: each service gets its own database and login role.
# No service may read another service's database - they talk over gRPC/HTTP and Kafka.
set -eu

create_db() {
  db="$1"; user="$2"; pass="$3"
  echo "creating database ${db} owned by ${user}"
  psql -v ON_ERROR_STOP=1 --username "$POSTGRES_USER" --dbname postgres <<SQL
CREATE ROLE ${user} LOGIN PASSWORD '${pass}';
CREATE DATABASE ${db} OWNER ${user};
REVOKE ALL ON DATABASE ${db} FROM PUBLIC;
SQL
}

create_db content_db  content_svc  "$CONTENT_DB_PASSWORD"
create_db catalog_db  catalog_svc  "$CATALOG_DB_PASSWORD"
create_db reco_db     reco_svc     "$RECO_DB_PASSWORD"
create_db keycloak_db keycloak_svc "$KEYCLOAK_DB_PASSWORD"
