// Package config 加载并校验运行配置。
//
// 依据《webMine 系统概要设计说明书》2.7.3：
//   - 配置文件键名点分 camelCase（db.rlsEnabled、storage.localRoot）。
//   - 环境变量为 WEBMINE_ + 点换下划线 + 全大写（db.rlsEnabled → WEBMINE_DB_RLS_ENABLED）。
//   - 生效优先级：环境变量 > config.prod.yaml > config.yaml > 内置默认值。
//   - 启动校验必填项（auth.secret ≥ 32 / db.dsn / storage.localRoot），不满足即退出。
//
// 这里不引 koanf/viper：只需 YAML 叠加 + 环境变量覆盖，标准库 + yaml.v3 足够，
// 少一个依赖就少一处现场装不上的风险（与 2.4 节「组件越少，现场部署失败面越小」同源）。
package config

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// EnvPrefix 所有环境变量的统一前缀（禁止裸键名）。
const EnvPrefix = "WEBMINE_"

// Duration 支持 "60s" / "30m" / "168h" 形式，兼容 YAML 与环境变量。
type Duration time.Duration

// D 返回标准库时长。
func (d Duration) D() time.Duration { return time.Duration(d) }

// String 便于日志输出。
func (d Duration) String() string { return time.Duration(d).String() }

// UnmarshalYAML 解析 "60s" 这类字面量。
func (d *Duration) UnmarshalYAML(value *yaml.Node) error { return d.UnmarshalText([]byte(value.Value)) }

// UnmarshalText 供环境变量覆盖复用。
func (d *Duration) UnmarshalText(b []byte) error {
	parsed, err := time.ParseDuration(strings.TrimSpace(string(b)))
	if err != nil {
		return fmt.Errorf("时长格式非法 %q（示例：60s / 30m / 168h）", strings.TrimSpace(string(b)))
	}
	*d = Duration(parsed)
	return nil
}

// Config 全部配置项（设计说明书 44 键 + server.webDist 共 45 键）。
//
// server.webDist 是 44 键之外新增的键：Go 进程直供静态资源，前端产物路径必须可配
// （现场可能装在非工作目录），不设键就只能硬编码。
type Config struct {
	App     AppConfig     `yaml:"app"`
	Server  ServerConfig  `yaml:"server"`
	DB      DBConfig      `yaml:"db"`
	Storage StorageConfig `yaml:"storage"`
	Redis   RedisConfig   `yaml:"redis"`
	Auth    AuthConfig    `yaml:"auth"`
	Task    TaskConfig    `yaml:"task"`
	Log     LogConfig     `yaml:"log"`
	Backup  BackupConfig  `yaml:"backup"`
	Geo     GeoConfig     `yaml:"geo"`
	Reserve ReserveConfig `yaml:"reserve"`
	Output  OutputConfig  `yaml:"output"`
}

// AppConfig 运行环境。
type AppConfig struct {
	Env string `yaml:"env"` // dev / test / prod
}

// ServerConfig HTTP 服务。
type ServerConfig struct {
	Port           int      `yaml:"port"`
	Mode           string   `yaml:"mode"` // release / debug
	ReadTimeout    Duration `yaml:"readTimeout"`
	WriteTimeout   Duration `yaml:"writeTimeout"`
	MaxBodyMB      int      `yaml:"maxBodyMB"`
	EnableCORS     bool     `yaml:"enableCORS"`
	TLSCert        string   `yaml:"tlsCert"`
	TLSKey         string   `yaml:"tlsKey"`
	MetricsEnabled bool     `yaml:"metricsEnabled"`
	WebDist        string   `yaml:"webDist"`
}

// Addr 监听地址。
func (s ServerConfig) Addr() string { return ":" + strconv.Itoa(s.Port) }

// TLSEnabled 证书与私钥同时非空才启用 HTTPS。
func (s ServerConfig) TLSEnabled() bool { return s.TLSCert != "" && s.TLSKey != "" }

// DBConfig 数据库连接。
type DBConfig struct {
	DSN             string `yaml:"dsn"`
	MaxOpen         int    `yaml:"maxOpen"`
	MaxIdle         int    `yaml:"maxIdle"`
	SlowThresholdMS int    `yaml:"slowThresholdMS"`
	RLSEnabled      bool   `yaml:"rlsEnabled"`
}

// StorageConfig 文件存储（3.4.5 / 7.5）。
type StorageConfig struct {
	Driver       string      `yaml:"driver"` // local / minio
	LocalRoot    string      `yaml:"localRoot"`
	PartTTLHours int         `yaml:"partTTLHours"` // 分片会话与 .part 保留时长
	PartSizeMB   int         `yaml:"partSizeMB"`   // 分片大小，默认 8 MB（与 7.5.1 partSize 对齐）
	MaxBodyMB    int         `yaml:"maxBodyMB"`    // 单请求体上限，默认 512 MB
	SignTTLSec   int         `yaml:"signTTLSec"`   // 签名下载链接默认有效期，默认 300 s
	Minio        MinioConfig `yaml:"minio"`
}

// MinioConfig 对象存储后端（storage.driver=minio 时必填）。
type MinioConfig struct {
	Endpoint  string `yaml:"endpoint"`
	AccessKey string `yaml:"accessKey"`
	SecretKey string `yaml:"secretKey"`
	Bucket    string `yaml:"bucket"`
	Region    string `yaml:"region"`
	UseSSL    bool   `yaml:"useSSL"`
}

// RedisConfig 缓存（可缺省，缺省时降级直查 PG）。
type RedisConfig struct {
	Enabled bool   `yaml:"enabled"`
	Addr    string `yaml:"addr"`
}

// AuthConfig 认证与账号锁定。
type AuthConfig struct {
	AccessTTL      Duration `yaml:"accessTTL"`
	RefreshTTL     Duration `yaml:"refreshTTL"`
	Secret         string   `yaml:"secret"`
	LoginFailLimit int      `yaml:"loginFailLimit"`
	LockMinutes    int      `yaml:"lockMinutes"`
}

// TaskConfig 任务中心。
type TaskConfig struct {
	Workers        int `yaml:"workers"`
	MaxAttempts    int `yaml:"maxAttempts"`
	PollIntervalMS int `yaml:"pollIntervalMS"`
	RetainDays     int `yaml:"retainDays"`
}

// LogConfig 日志。
type LogConfig struct {
	Level      string `yaml:"level"`
	Dir        string `yaml:"dir"`
	MaxSizeMB  int    `yaml:"maxSizeMB"`
	MaxBackups int    `yaml:"maxBackups"`
	AlertFile  string `yaml:"alertFile"`
}

// BackupConfig 备份目录（必须与库目录、文件根目录分盘）。
type BackupConfig struct {
	Dir string `yaml:"dir"`
}

// GeoConfig 地质数据与分析口径。
type GeoConfig struct {
	DefaultDatumMethod  string  `yaml:"defaultDatumMethod"`
	MaxDtmPoints        int64   `yaml:"maxDtmPoints"`
	DtmChunkSize        int     `yaml:"dtmChunkSize"`
	MaxImportRows       int     `yaml:"maxImportRows"`
	VolumeDiffThreshold float64 `yaml:"volumeDiffThreshold"`
}

// ReserveConfig 储量口径。
type ReserveConfig struct {
	CompareThreshold float64 `yaml:"compareThreshold"`
}

// OutputConfig 出图出表。
type OutputConfig struct {
	DrawingTimeoutSec int  `yaml:"drawingTimeoutSec"`
	ExportRetainDays  int  `yaml:"exportRetainDays"`
	DraftWatermark    bool `yaml:"draftWatermark"`
}

// Defaults 返回内置默认值（与 2.7.3 配置表逐键一致）。
func Defaults() *Config {
	return &Config{
		App: AppConfig{Env: "prod"},
		Server: ServerConfig{
			Port: 8080, Mode: "release",
			ReadTimeout: Duration(60 * time.Second), WriteTimeout: Duration(300 * time.Second),
			MaxBodyMB: 512, EnableCORS: false, MetricsEnabled: false, WebDist: "./web/dist",
		},
		DB: DBConfig{MaxOpen: 40, MaxIdle: 10, SlowThresholdMS: 500, RLSEnabled: false},
		Storage: StorageConfig{
			Driver: "local", LocalRoot: "./data", PartTTLHours: 24,
			PartSizeMB: 8, MaxBodyMB: 512, SignTTLSec: 300,
		},
		Redis: RedisConfig{Enabled: false, Addr: "127.0.0.1:6379"},
		Auth: AuthConfig{
			AccessTTL: Duration(30 * time.Minute), RefreshTTL: Duration(168 * time.Hour),
			LoginFailLimit: 5, LockMinutes: 10,
		},
		Task:   TaskConfig{Workers: 8, MaxAttempts: 3, PollIntervalMS: 500, RetainDays: 90},
		Log:    LogConfig{Level: "info", Dir: "./logs", MaxSizeMB: 100, MaxBackups: 30, AlertFile: "./logs/alert.log"},
		Backup: BackupConfig{Dir: "./backup"},
		Geo: GeoConfig{
			DefaultDatumMethod: "min_curvature", MaxDtmPoints: 5000000,
			DtmChunkSize: 50000, MaxImportRows: 50000, VolumeDiffThreshold: 0.03,
		},
		Reserve: ReserveConfig{CompareThreshold: 0.05},
		Output:  OutputConfig{DrawingTimeoutSec: 30, ExportRetainDays: 7, DraftWatermark: true},
	}
}

// PollInterval 任务抢占轮询间隔（由 pollIntervalMS 派生）。
func (t TaskConfig) PollInterval() time.Duration {
	return time.Duration(t.PollIntervalMS) * time.Millisecond
}

// Load 按「默认值 → config.yaml → config.prod.yaml → 环境变量」合并并校验。
func Load(dir string) (*Config, error) {
	cfg := Defaults()
	for _, name := range []string{"config.yaml", "config.prod.yaml"} {
		path := filepath.Join(dir, name)
		raw, err := os.ReadFile(path)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return nil, fmt.Errorf("读取配置 %s: %w", path, err)
		}
		if err := yaml.Unmarshal(raw, cfg); err != nil {
			return nil, fmt.Errorf("解析配置 %s: %w", path, err)
		}
	}
	if err := applyEnv(reflect.ValueOf(cfg).Elem(), ""); err != nil {
		return nil, err
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return cfg, nil
}

// Validate 启动强校验：任一不满足即拒绝启动（宁可不启动，不可带病运行）。
func (c *Config) Validate() error {
	var problems []string
	add := func(format string, args ...any) { problems = append(problems, fmt.Sprintf(format, args...)) }

	switch c.App.Env {
	case "dev", "test", "prod":
	default:
		add("app.env 必须是 dev/test/prod，当前 %q", c.App.Env)
	}
	if c.Server.Port < 1 || c.Server.Port > 65535 {
		add("server.port 越界：%d", c.Server.Port)
	}
	if (c.Server.TLSCert == "") != (c.Server.TLSKey == "") {
		add("server.tlsCert 与 server.tlsKey 必须同时配置或同时为空")
	}
	if c.Server.MaxBodyMB <= 0 {
		add("server.maxBodyMB 必须大于 0")
	}
	if strings.TrimSpace(c.Server.WebDist) == "" {
		add("server.webDist 不能为空")
	}
	if strings.TrimSpace(c.DB.DSN) == "" {
		add("db.dsn 不能为空")
	} else if !strings.HasPrefix(c.DB.DSN, "postgres://") && !strings.HasPrefix(c.DB.DSN, "postgresql://") {
		add("db.dsn 须以 postgres:// 或 postgresql:// 开头（pgx 与 golang-migrate 共用同一连接串）")
	}
	if c.DB.MaxOpen <= 0 {
		add("db.maxOpen 必须大于 0")
	}
	if c.DB.MaxIdle <= 0 || c.DB.MaxIdle > c.DB.MaxOpen {
		add("db.maxIdle 必须大于 0 且不大于 db.maxOpen（当前 %d/%d）", c.DB.MaxIdle, c.DB.MaxOpen)
	}
	if strings.TrimSpace(c.Storage.LocalRoot) == "" {
		add("storage.localRoot 不能为空")
	}
	if c.Storage.Driver != "local" && c.Storage.Driver != "minio" {
		add("storage.driver 只支持 local/minio，当前 %q", c.Storage.Driver)
	}
	if c.Storage.PartSizeMB <= 0 || c.Storage.PartSizeMB > 200 {
		add("storage.partSizeMB 须在 1~200 之间，当前 %d", c.Storage.PartSizeMB)
	}
	if c.Storage.MaxBodyMB < c.Storage.PartSizeMB {
		add("storage.maxBodyMB(%d) 不得小于 storage.partSizeMB(%d)", c.Storage.MaxBodyMB, c.Storage.PartSizeMB)
	}
	if c.Storage.PartTTLHours <= 0 {
		add("storage.partTTLHours 必须大于 0")
	}
	if c.Storage.SignTTLSec <= 0 {
		add("storage.signTTLSec 必须大于 0")
	}
	if c.Storage.Driver == "minio" {
		if strings.TrimSpace(c.Storage.Minio.Endpoint) == "" {
			add("storage.driver=minio 时 storage.minio.endpoint 不能为空")
		}
		if strings.TrimSpace(c.Storage.Minio.Bucket) == "" {
			add("storage.driver=minio 时 storage.minio.bucket 不能为空")
		}
		if strings.TrimSpace(c.Storage.Minio.AccessKey) == "" || strings.TrimSpace(c.Storage.Minio.SecretKey) == "" {
			add("storage.driver=minio 时 storage.minio.accessKey/secretKey 不能为空")
		}
	}
	if c.Redis.Enabled && strings.TrimSpace(c.Redis.Addr) == "" {
		add("redis.enabled=true 时 redis.addr 不能为空")
	}
	secret := strings.TrimSpace(c.Auth.Secret)
	if secret == "" {
		add("auth.secret 不能为空（生产必须由配置文件或 %sAUTH_SECRET 提供，禁止内置默认值）", EnvPrefix)
	} else if len(secret) < 32 {
		add("auth.secret 长度须 ≥ 32 字符，当前 %d", len(secret))
	}
	if c.Auth.AccessTTL.D() <= 0 || c.Auth.RefreshTTL.D() <= 0 {
		add("auth.accessTTL / auth.refreshTTL 必须为正时长")
	}
	if c.Auth.RefreshTTL.D() < c.Auth.AccessTTL.D() {
		add("auth.refreshTTL 必须大于 auth.accessTTL")
	}
	if c.Auth.LoginFailLimit <= 0 || c.Auth.LockMinutes <= 0 {
		add("auth.loginFailLimit / auth.lockMinutes 必须大于 0")
	}
	if c.Task.Workers <= 0 {
		add("task.workers 必须大于 0")
	}
	if c.Task.MaxAttempts <= 0 {
		add("task.maxAttempts 必须大于 0")
	}
	if c.Task.PollIntervalMS <= 0 {
		add("task.pollIntervalMS 必须大于 0")
	}
	if strings.TrimSpace(c.Log.Dir) == "" {
		add("log.dir 不能为空")
	}
	if strings.TrimSpace(c.Backup.Dir) == "" {
		add("backup.dir 不能为空")
	} else if overlaps(c.Backup.Dir, c.Storage.LocalRoot) {
		add("backup.dir 与 storage.localRoot 不得相同或互相包含（%s / %s）", c.Backup.Dir, c.Storage.LocalRoot)
	}
	if c.Geo.DefaultDatumMethod != "min_curvature" && c.Geo.DefaultDatumMethod != "tangent" {
		add("geo.defaultDatumMethod 只支持 min_curvature/tangent，当前 %q", c.Geo.DefaultDatumMethod)
	}
	if c.Geo.MaxDtmPoints <= 0 || c.Geo.DtmChunkSize <= 0 || c.Geo.MaxImportRows <= 0 {
		add("geo.maxDtmPoints / geo.dtmChunkSize / geo.maxImportRows 必须大于 0")
	}
	if c.Geo.VolumeDiffThreshold <= 0 || c.Geo.VolumeDiffThreshold >= 1 {
		add("geo.volumeDiffThreshold 须在 (0,1) 区间，当前 %v", c.Geo.VolumeDiffThreshold)
	}
	if c.Reserve.CompareThreshold <= 0 || c.Reserve.CompareThreshold >= 1 {
		add("reserve.compareThreshold 须在 (0,1) 区间，当前 %v", c.Reserve.CompareThreshold)
	}
	if c.Output.DrawingTimeoutSec <= 0 || c.Output.ExportRetainDays <= 0 {
		add("output.drawingTimeoutSec / output.exportRetainDays 必须大于 0")
	}

	if len(problems) == 0 {
		return nil
	}
	sort.Strings(problems)
	return fmt.Errorf("配置校验未通过（%d 项）：\n  - %s", len(problems), strings.Join(problems, "\n  - "))
}

// overlaps 判断两个目录是否相同或互为父子（跨盘符时 filepath 前缀不会命中）。
func overlaps(a, b string) bool {
	ca, cb := filepath.Clean(a), filepath.Clean(b)
	if ca == cb {
		return true
	}
	sep := string(os.PathSeparator)
	return strings.HasPrefix(ca+sep, cb+sep) || strings.HasPrefix(cb+sep, ca+sep)
}

// applyEnv 递归遍历结构体，按 yaml tag 组装点分键并读取 WEBMINE_* 环境变量。
func applyEnv(v reflect.Value, prefix string) error {
	t := v.Type()
	for i := 0; i < t.NumField(); i++ {
		field := t.Field(i)
		tag := strings.Split(field.Tag.Get("yaml"), ",")[0]
		if tag == "" || tag == "-" {
			continue
		}
		fv := v.Field(i)
		key := tag
		if prefix != "" {
			key = prefix + "." + tag
		}
		if fv.Kind() == reflect.Struct {
			if err := applyEnv(fv, key); err != nil {
				return err
			}
			continue
		}
		if !fv.CanSet() {
			continue
		}
		name := EnvName(key)
		raw, ok := os.LookupEnv(name)
		if !ok || strings.TrimSpace(raw) == "" {
			continue
		}
		if err := setFromString(fv, raw); err != nil {
			return fmt.Errorf("环境变量 %s 解析失败: %w", name, err)
		}
	}
	return nil
}

// EnvName 把点分 camelCase 键转换为 WEBMINE_ 前缀的 SNAKE_CASE 环境变量名。
// db.rlsEnabled → WEBMINE_DB_RLS_ENABLED；server.maxBodyMB → WEBMINE_SERVER_MAX_BODY_MB。
func EnvName(key string) string {
	parts := strings.Split(key, ".")
	for i, p := range parts {
		parts[i] = toSnake(p)
	}
	return EnvPrefix + strings.ToUpper(strings.Join(parts, "_"))
}

// toSnake camelCase/acronym → snake_case（maxBodyMB → max_body_mb，maxDTMPoints → max_dtm_points）。
func toSnake(s string) string {
	var b strings.Builder
	runes := []rune(s)
	for i, r := range runes {
		if r >= 'A' && r <= 'Z' {
			prevLower := i > 0 && (runes[i-1] >= 'a' && runes[i-1] <= 'z' || runes[i-1] >= '0' && runes[i-1] <= '9')
			nextLower := i+1 < len(runes) && runes[i+1] >= 'a' && runes[i+1] <= 'z'
			prevUpper := i > 0 && runes[i-1] >= 'A' && runes[i-1] <= 'Z'
			if i > 0 && (prevLower || (prevUpper && nextLower)) {
				b.WriteByte('_')
			}
			b.WriteRune(r + ('a' - 'A'))
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// setFromString 按字段类型解析环境变量值。
func setFromString(fv reflect.Value, raw string) error {
	raw = strings.TrimSpace(raw)
	switch fv.Kind() {
	case reflect.String:
		fv.SetString(raw)
	case reflect.Bool:
		b, err := strconv.ParseBool(raw)
		if err != nil {
			return err
		}
		fv.SetBool(b)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		if fv.Type() == reflect.TypeOf(Duration(0)) {
			var d Duration
			if err := d.UnmarshalText([]byte(raw)); err != nil {
				return err
			}
			fv.SetInt(int64(d))
			return nil
		}
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			return err
		}
		fv.SetInt(n)
	case reflect.Float32, reflect.Float64:
		f, err := strconv.ParseFloat(raw, 64)
		if err != nil {
			return err
		}
		fv.SetFloat(f)
	default:
		return fmt.Errorf("不支持的配置字段类型 %s", fv.Kind())
	}
	return nil
}
