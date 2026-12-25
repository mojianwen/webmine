# 官方 postgis 镜像不一定带 postgis_sfcgal（迁移 0023 要 CREATE EXTENSION postgis_sfcgal），
# 这里显式补装，避免迁移跑到 0023 直接失败。
FROM postgis/postgis:16-3.4
RUN apt-get update \
 && apt-get install -y --no-install-recommends postgresql-16-postgis-3-sfcgal \
 && rm -rf /var/lib/apt/lists/*
