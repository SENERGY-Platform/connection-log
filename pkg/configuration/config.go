/*
 * Copyright 2019 InfAI (CC SES)
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 *    http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */

package configuration

import (
	"encoding/json"
	"fmt"
	"log"
	"log/slog"
	"net/http"
	"os"
	"reflect"
	"regexp"
	"runtime/debug"
	"strconv"
	"strings"
	"time"

	struct_logger "github.com/SENERGY-Platform/go-service-base/struct-logger"
)

// DefaultGatewayHealthStaleAge is three heartbeat intervals of the gateway health report.
const DefaultGatewayHealthStaleAge = "15m"

// Defaults of the connection quality evaluation; zero or empty config values mean these.
const (
	DefaultConnectionQualityFlapMaxChanges = 3
	DefaultConnectionQualityFlapWindow     = "300s"
	DefaultConnectionQualityWorkHours      = "6-18"
	DefaultConnectionQualityDaytimeShare   = 0.9
	DefaultConnectionQualityDaytimeMin     = 3
)

type Config struct {
	MongoUrl               string `config:"secret"`
	MongoUser              string
	MongoPassword          string `config:"secret"`
	MongoAuthSource        string
	MongoDatabase          string
	MongodbTimeout         int64
	DeviceStateCollection  string
	GatewayStateCollection string

	// GatewayHealthCollection is written by connection-log-worker; this service only reads it.
	GatewayHealthCollection string
	// GatewayHealthStaleAge is a Go duration; a report received longer ago is marked stale.
	GatewayHealthStaleAge string

	// Connection quality thresholds. A device flaps if it changes state more than
	// ConnectionQualityFlapMaxChanges times within ConnectionQualityFlapWindow (Go duration).
	// Its outages are daytime-only if at least ConnectionQualityDaytimeShare of them, and at least
	// ConnectionQualityDaytimeMinOutages, start within ConnectionQualityWorkHours ("6-18": from 6:00
	// inclusive to 18:00 exclusive) in ConnectionQualityTimezone (IANA name, empty: the service's local time).
	ConnectionQualityFlapMaxChanges    int64
	ConnectionQualityFlapWindow        string
	ConnectionQualityWorkHours         string
	ConnectionQualityDaytimeShare      float64
	ConnectionQualityDaytimeMinOutages int64
	ConnectionQualityTimezone          string

	ServerPort       string
	PermissionsV2Url string

	// Postgres holds the connection history (TimescaleDB, tables device and gateway, written by connection-log-worker).
	// PostgresPort is int64 because the environment loader below only sets string, int64, bool, float64, slice and map fields.
	PostgresHost string
	PostgresPort int64
	PostgresUser string `config:"secret"`
	PostgresPw   string `config:"secret"`
	PostgresDb   string

	DeviceRepoUrl string

	HttpClientTimeout string

	LogLevel string       `json:"log_level"`
	logger   *slog.Logger `json:"-"`
}

// loads config from json in location and used environment variables (e.g ZookeeperUrl --> ZOOKEEPER_URL)
func Load(location string) (config Config, err error) {
	file, err := os.Open(location)
	if err != nil {
		log.Println("error on config load: ", err)
		return config, err
	}
	// defaults for fields a deployment's config.json may omit, e.g. because it predates them
	config = Config{
		MongoUrl:        "mongodb://localhost:27017",
		MongoAuthSource: "admin",
		MongoDatabase:   "connection_log",

		GatewayHealthCollection: "gatewayhealth",
		GatewayHealthStaleAge:   DefaultGatewayHealthStaleAge,

		ConnectionQualityFlapMaxChanges:    DefaultConnectionQualityFlapMaxChanges,
		ConnectionQualityFlapWindow:        DefaultConnectionQualityFlapWindow,
		ConnectionQualityWorkHours:         DefaultConnectionQualityWorkHours,
		ConnectionQualityDaytimeShare:      DefaultConnectionQualityDaytimeShare,
		ConnectionQualityDaytimeMinOutages: DefaultConnectionQualityDaytimeMin,
	}
	decoder := json.NewDecoder(file)
	err = decoder.Decode(&config)
	if err != nil {
		log.Println("invalid config json: ", err)
		return config, err
	}
	handleEnvironmentVars(&config)
	setDefaultHttpClient(config)
	return config, nil
}

func isSecret(field reflect.StructField) bool {
	return strings.Contains(field.Tag.Get("config"), "secret")
}

// plainConfig has none of Config's methods, so formatting or marshalling it does not recurse.
type plainConfig Config

// masked returns a copy in which every non-empty field tagged config:"secret" is replaced.
func (c Config) masked() plainConfig {
	v := reflect.ValueOf(&c).Elem()
	for i := 0; i < v.NumField(); i++ {
		if isSecret(v.Type().Field(i)) && v.Field(i).Kind() == reflect.String && v.Field(i).String() != "" {
			v.Field(i).SetString("***")
		}
	}
	return plainConfig(c)
}

func (c Config) MarshalJSON() ([]byte, error) {
	return json.Marshal(c.masked())
}

func (c Config) String() string {
	return fmt.Sprintf("%+v", c.masked())
}

func (c Config) GoString() string {
	return fmt.Sprintf("%#v", c.masked())
}

var camel = regexp.MustCompile("(^[^A-Z]*|[A-Z]*)([A-Z][^A-Z]+|$)")

func fieldNameToEnvName(s string) string {
	var a []string
	for _, sub := range camel.FindAllStringSubmatch(s, -1) {
		if sub[1] != "" {
			a = append(a, sub[1])
		}
		if sub[2] != "" {
			a = append(a, sub[2])
		}
	}
	return strings.ToUpper(strings.Join(a, "_"))
}

// preparations for docker
func handleEnvironmentVars(config *Config) {
	configValue := reflect.Indirect(reflect.ValueOf(config))
	configType := configValue.Type()
	for index := 0; index < configType.NumField(); index++ {
		fieldName := configType.Field(index).Name
		fieldConfig := configType.Field(index).Tag.Get("config")
		envName := fieldNameToEnvName(fieldName)
		envValue := os.Getenv(envName)
		if envValue != "" {
			if !strings.Contains(fieldConfig, "secret") {
				fmt.Println("use environment variable: ", envName, " = ", envValue)
			}
			if configValue.FieldByName(fieldName).Kind() == reflect.Int64 {
				i, _ := strconv.ParseInt(envValue, 10, 64)
				configValue.FieldByName(fieldName).SetInt(i)
			}
			if configValue.FieldByName(fieldName).Kind() == reflect.String {
				configValue.FieldByName(fieldName).SetString(envValue)
			}
			if configValue.FieldByName(fieldName).Kind() == reflect.Bool {
				b, _ := strconv.ParseBool(envValue)
				configValue.FieldByName(fieldName).SetBool(b)
			}
			if configValue.FieldByName(fieldName).Kind() == reflect.Float64 {
				f, _ := strconv.ParseFloat(envValue, 64)
				configValue.FieldByName(fieldName).SetFloat(f)
			}
			if configValue.FieldByName(fieldName).Kind() == reflect.Slice {
				val := []string{}
				for _, element := range strings.Split(envValue, ",") {
					val = append(val, strings.TrimSpace(element))
				}
				configValue.FieldByName(fieldName).Set(reflect.ValueOf(val))
			}
			if configValue.FieldByName(fieldName).Kind() == reflect.Map {
				value := map[string]string{}
				for _, element := range strings.Split(envValue, ",") {
					keyVal := strings.Split(element, ":")
					key := strings.TrimSpace(keyVal[0])
					val := strings.TrimSpace(keyVal[1])
					value[key] = val
				}
				configValue.FieldByName(fieldName).Set(reflect.ValueOf(value))
			}
		}
	}
}

func setDefaultHttpClient(config Config) {
	var err error
	http.DefaultClient.Timeout, err = time.ParseDuration(config.HttpClientTimeout)
	if err != nil {
		log.Println("WARNING: invalid http timeout --> no timeouts\n", err)
	}
}

func (this *Config) GetLogger() *slog.Logger {
	if this.logger == nil {
		info, ok := debug.ReadBuildInfo()
		project := ""
		org := ""
		if ok {
			if parts := strings.Split(info.Main.Path, "/"); len(parts) > 2 {
				project = strings.Join(parts[2:], "/")
				org = strings.Join(parts[:2], "/")
			}
		}
		this.logger = struct_logger.New(
			struct_logger.Config{
				Handler:    struct_logger.JsonHandlerSelector,
				Level:      this.LogLevel,
				TimeFormat: time.RFC3339Nano,
				TimeUtc:    true,
				AddMeta:    true,
			},
			os.Stdout,
			org,
			project,
		)
		slog.SetDefault(this.logger)
		slog.SetLogLoggerLevel(slog.LevelInfo)
	}
	return this.logger
}
