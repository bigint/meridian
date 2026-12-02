# Postgres for the lab's Umami, with its two scripts built in: Kaji runs
# accessories from images and mounts no files from the infra repository.
# primary-init.sh runs once, when the primary's data directory is created;
# replica.sh is a replica's command (sh /usr/local/bin/lab-replica).
FROM postgres:17-alpine
COPY primary-init.sh /docker-entrypoint-initdb.d/10-replication.sh
COPY replica.sh /usr/local/bin/lab-replica
