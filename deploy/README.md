# webMine 生产部署（Ubuntu + Docker）

> 形态：`db`（PostGIS + SFCGAL）+ `app`（Go 单进程，:8080 同时提供 `/api/v1` 与前端静态资源），不需要另配 Nginx。
> 所有命令在服务器仓库根目录 `/opt/webmine` 下执行。先执行一次，后续命令直接复用：
> ```bash
> export COMPOSE="docker compose -f /opt/webmine/deploy/docker-compose.prod.yml"
> ```

## 0. 服务器前置

- Ubuntu 22.04/24.04，建议 4C 8G 起（三维/算量占内存），系统盘外挂数据盘放 `/opt/webmine/data`。
- 安装 Docker 与 Compose 插件：

```bash
curl -fsSL https://get.docker.com | sh
sudo usermod -aG docker $USER && newgrp docker
docker compose version
```

- 放代码到 `/opt/webmine`（`git clone` 或 rsync；`.env`、`config.prod.yaml` 不入库）。

## 1. 生成配置与数据目录

```bash
cd /opt/webmine
mkdir -p data logs backup backups
sudo chown -R 10001:10001 data logs backup   # 容器内以 uid 10001 运行

cd deploy
cp env.example .env
cp config.prod.yaml.example config.prod.yaml
# 编辑 .env，填入：
#   POSTGRES_PASSWORD=$(openssl rand -hex 24)
#   AUTH_SECRET=$(openssl rand -hex 32)
```

## 2. 构建镜像

```bash
cd /opt/webmine
docker compose -f deploy/docker-compose.prod.yml build
```

## 3. 初始化数据库（迁移 → 种子 → 自检）

```bash
cd /opt/webmine
$COMPOSE up -d db
$COMPOSE run --rm app webmine-cli migrate up

# 管理员账号：密码必须显式传入，不要用内置默认值；seed 幂等，已存在账号不会被改密
$COMPOSE run --rm \
  -e WEBMINE_SEED_USER=admin \
  -e WEBMINE_SEED_PASSWORD='<设一个强密码>' \
  app webmine-cli seed

$COMPOSE run --rm app webmine-cli doctor
```

（可用 `docker compose -f deploy/docker-compose.prod.yml exec db psql -U webmine -d webmine -c "\dx"` 确认 `postgis`、`postgis_sfcgal`、`btree_gist` 三个扩展已装上。）

## 4. 启动与验收

```bash
$COMPOSE up -d
curl -fsS http://127.0.0.1:8080/healthz
```

通过标准：`status: ok`、`db: up`、`schemaVersion == requiredSchemaVersion`（当前 29）。
浏览器打开 `http://<服务器IP>:8080`，用 admin 登录、改一次密码。

防火墙：`sudo ufw allow OpenSSH && sudo ufw allow 8080/tcp && sudo ufw enable`（数据库端口不对外）。

## 5. 备份

```bash
chmod +x /opt/webmine/deploy/backup.sh
crontab -e   # 加一行：
# 0 2 * * * /opt/webmine/deploy/backup.sh >> /opt/webmine/backups/backup.log 2>&1
```

恢复（先停 app，恢复完再起）：

```bash
$COMPOSE stop app
$COMPOSE exec -T db pg_restore -U webmine -d webmine --clean --if-exists < /opt/webmine/backups/db-YYYY-MM-DD.dump
tar xzf /opt/webmine/backups/files-YYYY-MM-DD.tgz -C /opt/webmine
$COMPOSE start app
```

`.env` 与 `config.prod.yaml` 另存一份到备份盘（不含在脚本里）。

## 6. 升级与回滚

```bash
# 升级前：先打备份并给当前镜像打旧标签
docker tag webmine-api:latest webmine-api:rollback
/opt/webmine/deploy/backup.sh

cd /opt/webmine && git pull
$COMPOSE build
$COMPOSE run --rm app webmine-cli migrate up   # 先迁移，再换服务
$COMPOSE up -d
curl -fsS http://127.0.0.1:8080/healthz
```

回滚：`.env` 里 `APP_TAG=rollback` 后 `$COMPOSE up -d`；如本次迁移不兼容再 `$COMPOSE run --rm app webmine-cli migrate down 1`（先看迁移的 down 脚本是否可逆）。

## 7. 关键约束

| 项 | 说明 |
|---|---|
| 只跑 1 个 app 容器 | 内置任务 worker 池，多副本会互相抢任务，不要 `--scale app=2` |
| 停机给足时间 | compose 已设 `stop_grace_period: 45s`，让在途请求和任务优雅退出 |
| 密钥只走 `.env` | 环境变量覆盖配置文件；`config.prod.yaml` 不放密码 |
| 数据库端口不映射 | 只用 compose 内网访问；排查走 `$COMPOSE exec db psql ...` |
| 需要 HTTPS | 加一层 Caddy，app 端口改为 `127.0.0.1:8080:8080`，`reverse_proxy app:8080` |

## 8. 本机构建镜像 → 上传服务器（离线部署）

服务器不需要 Go/Node、不需要外网拉镜像；迁移脚本已打进镜像 `/app/migrations`，服务器放 `deploy/` 即可。

本机（Windows Git Bash，先启动 Docker Desktop，确认 `docker info` 为 `linux/x86_64`，与服务器 `uname -m` 一致）：

```bash
cd /e/webMine-platform
docker build -f deploy/Dockerfile -t webmine-api:20261224 -t webmine-api:latest .
docker build -f deploy/db/Dockerfile -t webmine-postgis:16-3.4 deploy/db
mkdir -p .tmp-release
docker save webmine-api:20261224 webmine-api:latest webmine-postgis:16-3.4 | gzip > .tmp-release/webmine-images-20261224.tar.gz
scp .tmp-release/webmine-images-20261224.tar.gz user@服务器IP:/opt/webmine/
```

服务器（`/opt/webmine`，`.env` 里设 `APP_TAG=20261224`）：

```bash
docker load -i /opt/webmine/webmine-images-20261224.tar.gz
$COMPOSE up -d --no-build db
$COMPOSE run --rm app webmine-cli migrate up
$COMPOSE up -d --no-build
curl -fsS http://127.0.0.1:8080/healthz
```

后续只改了业务代码时只传 app 镜像：`docker save webmine-api:20261224 -o ...`（不传 db 镜像）。
