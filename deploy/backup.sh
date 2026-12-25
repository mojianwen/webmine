#!/usr/bin/env bash
# webMine 每日备份：数据库 + 上传/导出文件，只保留最近 14 天
# 建议 crontab：0 2 * * * /opt/webmine/deploy/backup.sh >> /opt/webmine/backups/backup.log 2>&1
set -euo pipefail

BASE=/opt/webmine
COMPOSE="docker compose -f $BASE/deploy/docker-compose.prod.yml"
DEST="$BASE/backups"
DAY=$(date +%F)

mkdir -p "$DEST"

# 1) 数据库：custom 格式，pg_restore 可直接恢复
$COMPOSE exec -T db pg_dump -U webmine -d webmine -Fc > "$DEST/db-$DAY.dump"

# 2) 上传文件与导出物（运行数据目录）
tar czf "$DEST/files-$DAY.tgz" -C "$BASE" data backup

# 3) 只清理本脚本产物，且限定在备份目录内
find "$DEST" -maxdepth 1 -type f \( -name 'db-*.dump' -o -name 'files-*.tgz' \) -mtime +14 -delete
