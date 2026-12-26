package vod

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/grootgordon/OpenVaaS/pkg/identity"
	"github.com/grootgordon/OpenVaaS/pkg/idgen"
	"github.com/grootgordon/OpenVaaS/pkg/openapi"
)

// CDN configuration function names.
const (
	FnCacheExpired      = "cache_expired"
	FnRefererWhiteList  = "referer_white_list"
	FnRefererBlackList  = "referer_black_list"
	FnURLAuth           = "url_auth"
	FnIgnoreQueryString = "ignore_query_string"
	FnSetResponseHeader = "set_resp_header"
	FnCORS              = "cors"
	FnHTTPS             = "https"
	FnOrigin            = "origin"
)

// DomainDTO is the API representation of a CDN domain.
type DomainDTO struct {
	DomainName    string    `json:"DomainName"`
	CNAME         string    `json:"Cname"`
	DomainStatus  string    `json:"DomainStatus"`
	SourceType    string    `json:"SourceType"`
	OriginAddress string    `json:"OriginAddress"`
	Description   string    `json:"Description"`
	GmtCreated    time.Time `json:"GmtCreated"`
	GmtModified   time.Time `json:"GmtModified"`
	UserID        int64     `json:"UserId"`
}

func domainDTO(d *Domain) DomainDTO {
	status := "enabled"
	if d.Status != "Enabled" {
		status = "disabled"
	}
	return DomainDTO{
		DomainName: d.DomainName, CNAME: d.CNAME, DomainStatus: status, SourceType: d.SourceType,
		OriginAddress: d.OriginAddress, Description: d.Description, GmtCreated: d.CreatedAt,
		GmtModified: d.UpdatedAt, UserID: d.TenantID,
	}
}

var domainPattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+$`)

const defaultCacheExpired = `[
 {"type":"suffix","content":"ts","ttl":2592000},
 {"type":"suffix","content":"m4s","ttl":2592000},
 {"type":"suffix","content":"m3u8","ttl":3600},
 {"type":"suffix","content":"mp4","ttl":604800},
 {"type":"suffix","content":"jpg","ttl":2592000},
 {"type":"suffix","content":"png","ttl":2592000},
 {"type":"all","content":"","ttl":86400}]`

// AddDomain registers a CDN domain for a tenant.
func (s *Service) AddDomain(ctx context.Context, tenantID int64, name, sourceType, originAddress, description string) (*Domain, error) {
	name = strings.ToLower(strings.TrimSpace(name))
	if name == "" {
		return nil, openapi.MissingParameter("DomainName")
	}
	if !domainPattern.MatchString(name) || len(name) > 128 {
		return nil, openapi.InvalidParameter("DomainName %q is not a valid domain name", name)
	}
	// Reserve automatically allocated hostnames, including those belonging
	// to accounts that have yet to provision their first resource.
	suffix := "." + s.cfg.CDN.CNAMESuffix
	if strings.HasPrefix(name, s.cfg.CDN.DomainPrefix) && strings.HasSuffix(name, suffix) {
		digits := strings.TrimSuffix(strings.TrimPrefix(name, s.cfg.CDN.DomainPrefix), suffix)
		if digits != "" && strings.Trim(digits, "0123456789") == "" && digits != fmt.Sprint(tenantID) {
			return nil, openapi.Forbidden("this playback domain is reserved for a different account")
		}
	}
	if sourceType == "" {
		sourceType = "oss"
	}
	if sourceType != "oss" && sourceType != "self" {
		return nil, openapi.InvalidParameter("SourceType must be oss or self")
	}
	if sourceType == "self" {
		if _, err := s.checkURL(ctx, "OriginAddress", originAddress); err != nil {
			return nil, err
		}
	}
	if _, err := s.store.GetDomainAny(ctx, name); err == nil {
		return nil, openapi.Conflict("EntityAlreadyExists.Domain", "domain %q is already added", name)
	} else if !isNotFoundCode(err, "InvalidDomainName.NotFound") {
		return nil, err
	}
	if _, err := s.settingsRow(ctx, tenantID); err != nil {
		return nil, err
	}
	d := &Domain{
		DomainName: name, TenantID: tenantID, CNAME: name + "." + s.cfg.CDN.CNAMESuffix, Status: "Enabled",
		SourceType: sourceType, OriginAddress: originAddress, Description: description,
	}
	defaults := map[string]string{
		FnCacheExpired:      defaultCacheExpired,
		FnURLAuth:           `{"type":"a","ttl":3600}`,
		FnCORS:              "on",
		FnIgnoreQueryString: "off",
	}
	if err := s.store.createDomain(ctx, d, defaults); err != nil {
		return nil, err
	}
	return d, nil
}

func (s *Service) ensureDefaultDomain(ctx context.Context, tenantID int64) error {
	name := fmt.Sprintf("%s%d.%s", s.cfg.CDN.DomainPrefix, tenantID, s.cfg.CDN.CNAMESuffix)
	if d, err := s.store.GetDomainAny(ctx, name); err == nil {
		if d.TenantID != tenantID {
			return openapi.Conflict("EntityAlreadyExists.Domain", "reserved playback domain is unavailable")
		}
		return nil
	} else if !isNotFoundCode(err, "InvalidDomainName.NotFound") {
		return err
	}
	if _, err := s.AddDomain(ctx, tenantID, name, "oss", "", "default playback domain"); err != nil {
		if openapi.IsCode(err, "EntityAlreadyExists.Domain") {
			if _, getErr := s.store.GetDomain(ctx, tenantID, name); getErr == nil {
				return nil
			}
		}
		return err
	}
	return nil
}

func (s *Service) UpdateDomain(ctx context.Context, tenantID int64, name, sourceType, originAddress, description, status string) (*Domain, error) {
	d, err := s.store.GetDomain(ctx, tenantID, name)
	if err != nil {
		return nil, err
	}
	if sourceType != "" {
		if sourceType != "oss" && sourceType != "self" {
			return nil, openapi.InvalidParameter("SourceType must be oss or self")
		}
		d.SourceType = sourceType
	}
	if originAddress != "" {
		d.OriginAddress = originAddress
	}
	if description != "" {
		d.Description = description
	}
	switch strings.ToLower(status) {
	case "":
	case "enabled", "enable", "on":
		d.Status = "Enabled"
	case "disabled", "disable", "off":
		d.Status = "Disabled"
	default:
		return nil, openapi.InvalidParameter("DomainStatus must be enabled or disabled")
	}
	if d.SourceType == "self" {
		if _, err := s.checkURL(ctx, "OriginAddress", d.OriginAddress); err != nil {
			return nil, err
		}
	}
	if err := s.store.UpdateDomain(ctx, d); err != nil {
		return nil, err
	}
	return d, nil
}

func (s *Service) DeleteDomain(ctx context.Context, tenantID int64, name string) error {
	return s.store.DeleteDomain(ctx, tenantID, name)
}

// FunctionArg is one argument of a CDN configuration function.
type FunctionArg struct {
	ArgName  string `json:"argName"`
	ArgValue string `json:"argValue"`
}

// FunctionSpec is one function in BatchSetVodDomainConfigs.
type FunctionSpec struct {
	FunctionArgs []FunctionArg `json:"functionArgs"`
}

func validateFunction(name, value string) error {
	switch name {
	case FnCacheExpired:
		var rules []struct {
			Type    string `json:"type"`
			Content string `json:"content"`
			TTL     int64  `json:"ttl"`
		}
		if err := json.Unmarshal([]byte(value), &rules); err != nil {
			return openapi.InvalidParameter("cache_expired must be a JSON array of {type, content, ttl}: %v", err)
		}
		for _, r := range rules {
			switch r.Type {
			case "suffix", "path", "all":
			default:
				return openapi.InvalidParameter("cache_expired rule type %q must be suffix, path or all", r.Type)
			}
			if r.TTL < 0 {
				return openapi.InvalidParameter("cache_expired ttl must not be negative")
			}
		}
	case FnRefererWhiteList, FnRefererBlackList:
		var v struct {
			AllowEmpty any      `json:"allow_empty"`
			ReferList  []string `json:"refer_list"`
		}
		if err := json.Unmarshal([]byte(value), &v); err != nil {
			return openapi.InvalidParameter("%s must be a JSON object {allow_empty, refer_list}: %v", name, err)
		}
	case FnURLAuth:
		var v struct {
			Type string `json:"type"`
			TTL  int64  `json:"ttl"`
		}
		if err := json.Unmarshal([]byte(value), &v); err != nil {
			return openapi.InvalidParameter("url_auth must be a JSON object {type, key, ttl}: %v", err)
		}
		switch strings.ToLower(v.Type) {
		case AuthTypeA, AuthTypeB, AuthTypeC:
		default:
			return openapi.InvalidParameter("url_auth type must be a, b or c")
		}
		if v.TTL < 0 || v.TTL > 365*86400 {
			return openapi.InvalidParameter("url_auth ttl must be between 0 and 31536000 seconds")
		}
	case FnIgnoreQueryString, FnCORS:
		if value != "on" && value != "off" {
			return openapi.InvalidParameter("%s must be on or off", name)
		}
	case FnSetResponseHeader:
		var m map[string]string
		if err := json.Unmarshal([]byte(value), &m); err != nil {
			return openapi.InvalidParameter("set_resp_header must be a JSON object of header name / value pairs")
		}
		for k, value := range m {
			if k == "" || strings.ContainsAny(k, ":\r\n") || strings.ContainsAny(value, "\r\n") {
				return openapi.InvalidParameter("set_resp_header contains an invalid header name")
			}
		}
	case FnHTTPS:
		if value != "on" && value != "off" && !strings.HasPrefix(strings.TrimSpace(value), "{") {
			return openapi.InvalidParameter("https must be on, off or a JSON object")
		}
	case FnOrigin:
		if !strings.HasPrefix(strings.TrimSpace(value), "{") {
			return openapi.InvalidParameter("origin must be a JSON object")
		}
	default:
		return openapi.InvalidParameter("function %q is not supported", name)
	}
	return nil
}

// SetDomainConfigs applies configuration functions to one or more domains.
func (s *Service) SetDomainConfigs(ctx context.Context, tenantID int64, domainNames []string, functions []FunctionSpec) error {
	if len(domainNames) == 0 {
		return openapi.MissingParameter("DomainNames")
	}
	if len(functions) == 0 {
		return openapi.MissingParameter("Functions")
	}
	changes := make(map[string]string)
	for _, f := range functions {
		if len(f.FunctionArgs) == 0 {
			return openapi.InvalidParameter("each function requires at least one argument")
		}
		arg := f.FunctionArgs[0]
		name := arg.ArgName
		value := arg.ArgValue
		if name == "status" && len(f.FunctionArgs) > 1 {
			// {argName: status, argValue: off}, {argName: <function>, argValue: <config>}
			name, value = f.FunctionArgs[1].ArgName, f.FunctionArgs[1].ArgValue
			if strings.EqualFold(arg.ArgValue, "off") {
				value = ""
			}
		}
		if name == "status" {
			return openapi.InvalidParameter("function name is missing")
		}
		if value == "" || strings.EqualFold(value, "off") {
			changes[name] = ""
			continue
		}
		if err := validateFunction(name, value); err != nil {
			return err
		}
		changes[name] = value
	}
	return s.store.setDomainConfigs(ctx, tenantID, domainNames, changes)
}

// DomainConfigDTO is the API representation of one configuration function.
type DomainConfigDTO struct {
	FunctionName string        `json:"FunctionName"`
	ConfigID     string        `json:"ConfigId"`
	Status       string        `json:"Status"`
	FunctionArgs []FunctionArg `json:"FunctionArgs"`
}

func (s *Service) DescribeDomainConfigs(ctx context.Context, tenantID int64, domainName string, functionNames []string) ([]DomainConfigDTO, error) {
	if _, err := s.store.GetDomain(ctx, tenantID, domainName); err != nil {
		return nil, err
	}
	configs, err := s.store.ListDomainConfigs(ctx, tenantID, domainName)
	if err != nil {
		return nil, err
	}
	want := map[string]bool{}
	for _, f := range functionNames {
		want[f] = true
	}
	out := []DomainConfigDTO{}
	for _, c := range configs {
		if len(want) > 0 && !want[c.FunctionName] {
			continue
		}
		out = append(out, DomainConfigDTO{
			FunctionName: c.FunctionName, ConfigID: domainName + ":" + c.FunctionName, Status: "success",
			FunctionArgs: []FunctionArg{{ArgName: c.FunctionName, ArgValue: c.Config}},
		})
	}
	return out, nil
}

// ---------------------------------------------------------------- edge sync

type edgeURLAuth struct {
	Enabled bool   `json:"Enabled"`
	Type    string `json:"Type"`
	Key     string `json:"Key"`
	Timeout int64  `json:"Timeout"`
}

type edgeReferer struct {
	WhiteList  []string `json:"WhiteList"`
	BlackList  []string `json:"BlackList"`
	AllowEmpty bool     `json:"AllowEmpty"`
}

type edgeCacheRule struct {
	Type    string `json:"Type"`
	Content string `json:"Content"`
	TTL     int64  `json:"TTL"`
}

// EdgeDomain is the domain configuration handed to edge nodes.
type EdgeDomain struct {
	DomainName        string            `json:"DomainName"`
	TenantID          int64             `json:"TenantId"`
	Status            string            `json:"Status"`
	Bucket            string            `json:"Bucket"`
	Store             string            `json:"Store"`
	OriginType        string            `json:"OriginType"`
	OriginAddress     string            `json:"OriginAddress"`
	URLAuth           edgeURLAuth       `json:"UrlAuth"`
	Referer           edgeReferer       `json:"Referer"`
	CacheExpired      []edgeCacheRule   `json:"CacheExpired"`
	IgnoreQueryString bool              `json:"IgnoreQueryString"`
	CORS              bool              `json:"Cors"`
	ResponseHeaders   map[string]string `json:"ResponseHeaders"`
}

func truthy(v any) bool {
	switch t := v.(type) {
	case bool:
		return t
	case string:
		return t == "true" || t == "on" || t == "1"
	case float64:
		return t != 0
	}
	return false
}

// errEdgeNotModified tells the caller that the version it already holds
// matches the current configuration, so the body is skipped.
var errEdgeNotModified = errors.New("edge configuration unchanged")

// edgeConfigVersion derives a stable fingerprint of every input of
// EdgeDomains: the domain rows, their configuration functions, the tenant
// settings and the owner accounts. Row counts guard against writes that
// share one millisecond timestamp; the account tuples make a disabled,
// deleted or role-changed account invalidate every cached copy (identity
// bumps the account row's updated_at when its status changes). The value is
// an FNV-1a hash, so unchanged data yields the same version across polls and
// restarts, and a poll that carries this version back is answered 304
// instead of resending the whole configuration.
func edgeConfigVersion(domains []Domain, settings []TenantSettings, configs []DomainConfig, accounts map[int64]*identity.Tenant, deleted map[int64]bool) int64 {
	h := fnv.New64a()
	maxUpdated := func(times []int64) int64 {
		var m int64
		for _, t := range times {
			if t > m {
				m = t
			}
		}
		return m
	}
	domainUpdated := make([]int64, len(domains))
	for i, d := range domains {
		domainUpdated[i] = d.UpdatedAt.UnixMilli()
	}
	settingUpdated := make([]int64, len(settings))
	for i, t := range settings {
		settingUpdated[i] = t.UpdatedAt.UnixMilli()
	}
	configUpdated := make([]int64, len(configs))
	for i, c := range configs {
		configUpdated[i] = c.UpdatedAt.UnixMilli()
	}
	fmt.Fprintf(h, "domains=%d/max=%d;", len(domains), maxUpdated(domainUpdated))
	fmt.Fprintf(h, "settings=%d/max=%d;", len(settings), maxUpdated(settingUpdated))
	fmt.Fprintf(h, "configs=%d/max=%d;", len(configs), maxUpdated(configUpdated))
	ids := make([]int64, 0, len(accounts)+len(deleted))
	for id := range accounts {
		ids = append(ids, id)
	}
	for id := range deleted {
		if _, ok := accounts[id]; !ok {
			ids = append(ids, id)
		}
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	for _, id := range ids {
		if deleted[id] {
			fmt.Fprintf(h, "account=%d/deleted;", id)
			continue
		}
		a := accounts[id]
		fmt.Fprintf(h, "account=%d/status=%s/role=%s/updated=%d;", id, a.Status, a.Role, a.UpdatedAt.UnixMilli())
	}
	// JSON clients parse the version as a float64, so it must fit the 53 bit
	// mantissa to survive the round trip bit for bit.
	v := int64(h.Sum64() & (1<<53 - 1))
	if v == 0 {
		v = 1 // 0 means "no version" in the wire contract
	}
	return v
}

// EdgeDomains builds the complete domain configuration for edge nodes, and
// the fingerprint of the inputs it built it from. The queries are a fixed
// number plus one account lookup per distinct owner tenant: the one node era
// re-read the account, settings and configs of every domain on every poll of
// every node. When clientVersion matches the fingerprint and the caller
// identified itself as a node (allowNotModified), errEdgeNotModified is
// returned instead of the body.
func (s *Service) EdgeDomains(ctx context.Context, clientVersion int64, allowNotModified bool) ([]EdgeDomain, int64, error) {
	domains, err := s.store.ListAllDomains(ctx)
	if err != nil {
		return nil, 0, err
	}
	settings, err := s.store.ListAllSettings(ctx)
	if err != nil {
		return nil, 0, err
	}
	configs, err := s.store.ListAllDomainConfigs(ctx)
	if err != nil {
		return nil, 0, err
	}
	settingsByTenant := make(map[int64]*TenantSettings, len(settings))
	for i := range settings {
		settingsByTenant[settings[i].TenantID] = &settings[i]
	}
	configsByDomain := make(map[string][]DomainConfig, len(domains))
	for _, c := range configs {
		configsByDomain[c.DomainName] = append(configsByDomain[c.DomainName], c)
	}
	// One account lookup per distinct owner tenant, in domain order, so the
	// first error matches the per domain implementation this replaces.
	accounts := map[int64]*identity.Tenant{}
	deleted := map[int64]bool{}
	for _, d := range domains {
		if deleted[d.TenantID] {
			continue
		}
		if _, seen := accounts[d.TenantID]; !seen {
			account, err := s.ident.GetTenant(ctx, d.TenantID)
			if openapi.IsCode(err, "EntityNotExists.User") {
				deleted[d.TenantID] = true
				continue
			}
			if err != nil {
				return nil, 0, err
			}
			accounts[d.TenantID] = account
		}
		if _, ok := settingsByTenant[d.TenantID]; !ok {
			return nil, 0, notFound("EntityNotExists.User", "user settings do not exist")
		}
	}
	version := edgeConfigVersion(domains, settings, configs, accounts, deleted)
	if allowNotModified && clientVersion != 0 && clientVersion == version {
		return nil, version, errEdgeNotModified
	}
	out := make([]EdgeDomain, 0, len(domains))
	for i := range domains {
		d := &domains[i]
		if deleted[d.TenantID] {
			continue
		}
		ed := EdgeDomain{
			DomainName: d.DomainName, TenantID: d.TenantID, Status: d.Status, OriginType: d.SourceType,
			OriginAddress: d.OriginAddress, CacheExpired: []edgeCacheRule{}, ResponseHeaders: map[string]string{},
			URLAuth: edgeURLAuth{Type: AuthTypeA},
		}
		account := accounts[d.TenantID]
		if account.Status != identity.StatusActive || account.Role != identity.RoleUser {
			ed.Status = "Disabled"
		}
		st := settingsByTenant[d.TenantID]
		ed.Bucket, ed.Store = st.Bucket, st.Store
		for _, c := range configsByDomain[d.DomainName] {
			switch c.FunctionName {
			case FnCacheExpired:
				var rules []edgeCacheRule
				if json.Unmarshal([]byte(c.Config), &rules) == nil {
					ed.CacheExpired = rules
				}
			case FnURLAuth:
				ed.URLAuth, err = decodeURLAuth(c.Config, st.PlayKey)
				if err != nil {
					return nil, 0, err
				}
			case FnRefererWhiteList:
				var v struct {
					AllowEmpty any      `json:"allow_empty"`
					ReferList  []string `json:"refer_list"`
				}
				if json.Unmarshal([]byte(c.Config), &v) == nil {
					ed.Referer.WhiteList, ed.Referer.AllowEmpty = v.ReferList, truthy(v.AllowEmpty)
				}
			case FnRefererBlackList:
				var v struct {
					ReferList []string `json:"refer_list"`
				}
				if json.Unmarshal([]byte(c.Config), &v) == nil {
					ed.Referer.BlackList = v.ReferList
				}
			case FnIgnoreQueryString:
				ed.IgnoreQueryString = c.Config == "on"
			case FnCORS:
				ed.CORS = c.Config == "on"
			case FnSetResponseHeader:
				var m map[string]string
				if json.Unmarshal([]byte(c.Config), &m) == nil {
					for k, v := range m {
						ed.ResponseHeaders[k] = v
					}
				}
			}
		}
		out = append(out, ed)
	}
	return out, version, nil
}

// EdgeTasks returns maintenance tasks for edge nodes with id > since. A node
// id scopes the pending set to the tasks that node has not acknowledged;
// without one the legacy global acked flag decides.
func (s *Service) EdgeTasks(ctx context.Context, since int64, limit int, node string) ([]EdgeTask, int64, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	return s.store.ListPendingEdgeTasks(ctx, since, limit, node)
}

// AckEdgeTasks records task acknowledgements. An empty node keeps the legacy
// global flag; a node id records a per node acknowledgement and still marks
// the refresh task Success on the first acknowledgement.
func (s *Service) AckEdgeTasks(ctx context.Context, ids []int64, node string) error {
	return s.store.AckEdgeTasks(ctx, ids, node)
}

// ReportEdgeUsage stores hourly counters reported by an edge node.
func (s *Service) ReportEdgeUsage(ctx context.Context, usage []DomainUsage) error {
	for _, u := range usage {
		if u.DomainName == "" || u.HourTs <= 0 {
			continue
		}
		if err := s.store.SetDomainUsage(ctx, u); err != nil {
			return err
		}
	}
	return nil
}

// ---------------------------------------------------------------- refresh / preload / usage

func parseObjectPath(p string) (domain, objectPath string) {
	p = strings.TrimSpace(p)
	if strings.HasPrefix(p, "http://") || strings.HasPrefix(p, "https://") {
		if u, err := url.Parse(p); err == nil {
			return strings.ToLower(u.Hostname()), u.Path
		}
	}
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	return "", p
}

func (s *Service) createRefreshTask(ctx context.Context, tenantID int64, taskType, objectPath string) (*RefreshTask, error) {
	if strings.TrimSpace(objectPath) == "" {
		return nil, openapi.MissingParameter("ObjectPath")
	}
	domain, p := parseObjectPath(objectPath)
	if domain == "*" || p == "" || !strings.HasPrefix(p, "/") {
		return nil, openapi.InvalidParameter("ObjectPath must be a URL or path")
	}
	d, err := s.resolveDomain(ctx, tenantID, domain)
	if err != nil {
		return nil, err
	}
	domain = d.DomainName
	t := &RefreshTask{TaskID: idgen.Hex(16), TenantID: tenantID, TaskType: taskType, DomainName: domain, ObjectPath: p, Status: "Pending"}
	if err := s.store.CreateRefreshTask(ctx, t); err != nil {
		return nil, err
	}
	return t, nil
}

// RefreshObjects submits a cache refresh (File) or directory purge (Directory).
func (s *Service) RefreshObjects(ctx context.Context, tenantID int64, objectPath, objectType string) (*RefreshTask, error) {
	taskType := "Refresh"
	switch strings.ToLower(objectType) {
	case "", "file":
	case "directory", "dir":
		taskType = "Dir"
	default:
		return nil, openapi.InvalidParameter("ObjectType must be File or Directory")
	}
	return s.createRefreshTask(ctx, tenantID, taskType, objectPath)
}

// PreloadObjects submits a cache preload.
func (s *Service) PreloadObjects(ctx context.Context, tenantID int64, objectPath string) (*RefreshTask, error) {
	return s.createRefreshTask(ctx, tenantID, "Preload", objectPath)
}

// RefreshTaskDTO is the API representation of a refresh / preload task.
type RefreshTaskDTO struct {
	TaskID       string    `json:"TaskId"`
	ObjectPath   string    `json:"ObjectPath"`
	ObjectType   string    `json:"ObjectType"`
	DomainName   string    `json:"DomainName"`
	Status       string    `json:"Status"`
	CreationTime time.Time `json:"CreationTime"`
	ProcessRate  string    `json:"ProcessRate"`
}

func refreshTaskDTO(t RefreshTask) RefreshTaskDTO {
	objectType := "File"
	if t.TaskType == "Dir" {
		objectType = "Directory"
	}
	rate := "0%"
	if t.Status == "Success" {
		rate = "100%"
	}
	return RefreshTaskDTO{
		TaskID: t.TaskID, ObjectPath: t.ObjectPath, ObjectType: objectType, DomainName: t.DomainName,
		Status: strings.ToLower(t.Status), CreationTime: t.CreatedAt, ProcessRate: rate,
	}
}

func (s *Service) ListRefreshTasks(ctx context.Context, tenantID int64, taskTypes []string, pageNo, pageSize int) ([]RefreshTaskDTO, int64, error) {
	tasks, total, err := s.store.ListRefreshTasks(ctx, tenantID, taskTypes, pageNo, pageSize)
	if err != nil {
		return nil, 0, err
	}
	out := make([]RefreshTaskDTO, 0, len(tasks))
	for _, t := range tasks {
		out = append(out, refreshTaskDTO(t))
	}
	return out, total, nil
}

// DomainUsageDTO is one hourly usage sample.
type DomainUsageDTO struct {
	TimeStamp string  `json:"TimeStamp"`
	Flow      int64   `json:"Flow"`
	Count     int64   `json:"Count"`
	HitBytes  int64   `json:"HitBytes"`
	HitRate   float64 `json:"HitRate"`
}

func (s *Service) DomainUsage(ctx context.Context, tenantID int64, domainName string, start, end time.Time) ([]DomainUsageDTO, error) {
	if _, err := s.store.GetDomain(ctx, tenantID, domainName); err != nil {
		return nil, err
	}
	if end.IsZero() {
		end = time.Now()
	}
	if start.IsZero() {
		start = end.Add(-24 * time.Hour)
	}
	usage, err := s.store.ListDomainUsage(ctx, tenantID, domainName, start, end)
	if err != nil {
		return nil, err
	}
	out := make([]DomainUsageDTO, 0, len(usage))
	for _, u := range usage {
		rate := 0.0
		if u.TrafficBytes > 0 {
			rate = float64(u.HitBytes) / float64(u.TrafficBytes)
		}
		out = append(out, DomainUsageDTO{
			TimeStamp: time.Unix(u.HourTs, 0).UTC().Format("2006-01-02T15:04:05Z"), Flow: u.TrafficBytes,
			Count: u.Requests, HitBytes: u.HitBytes, HitRate: rate,
		})
	}
	return out, nil
}

// UsageDTO is one daily metering record of a tenant.
type UsageDTO struct {
	Date             string  `json:"Date"`
	StorageBytes     int64   `json:"StorageBytes"`
	TranscodeSeconds float64 `json:"TranscodeSeconds"`
	CDNTrafficBytes  int64   `json:"CDNTrafficBytes"`
	CDNRequests      int64   `json:"CDNRequests"`
}

func (s *Service) Usage(ctx context.Context, tenantID int64, start, end time.Time) ([]UsageDTO, error) {
	if end.IsZero() {
		end = time.Now()
	}
	if start.IsZero() {
		start = end.AddDate(0, 0, -30)
	}
	rows, err := s.store.ListUsage(ctx, tenantID, start, end)
	if err != nil {
		return nil, err
	}
	out := make([]UsageDTO, 0, len(rows))
	for _, r := range rows {
		out = append(out, UsageDTO{Date: r.Date, StorageBytes: r.StorageBytes, TranscodeSeconds: r.TranscodeSeconds,
			CDNTrafficBytes: r.CDNTrafficBytes, CDNRequests: r.CDNRequests})
	}
	return out, nil
}

// RollUpUsage refreshes the daily storage and CDN metering records.
func (s *Service) RollUpUsage(ctx context.Context) error {
	ids, err := s.store.ListTenantIDs(ctx)
	if err != nil {
		return err
	}
	for _, id := range ids {
		bytes, err := s.store.StorageBytes(ctx, id)
		if err != nil {
			return err
		}
		if err := s.store.SetStorageBytes(ctx, id, bytes); err != nil {
			return err
		}
	}
	return s.store.RollUpCDNUsage(ctx)
}
