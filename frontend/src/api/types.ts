export interface ClickHouseConfig {
  protocol: string;
  host: string;
  port: number;
  database: string;
  username: string;
  password?: string;
  secure: boolean;
}

export interface ClickHouseConfigResponse {
  protocol: string;
  host: string;
  port: number;
  database: string;
  username: string;
  has_password: boolean;
  secure: boolean;
  connected: boolean;
  version: string;
  latency_ms: number;
  last_error?: string;
}

// AI access (MCP endpoint) state; the token itself is never returned here
export interface McpSettings {
  enabled: boolean;
  has_token: boolean;
  token_hint: string;
  token_created_at: string;
  endpoint_path: string;
  tools: string[];
}

// Hourly pre-aggregation (rollup) kept in ClickHouse by the panel
export interface RollupStatus {
  enabled: boolean;
  backfill_days: number;
  tables_ready: boolean;
  timezone_aligned: boolean;
  working: boolean;
  done_hours: number;
  pending_hours: number;
  covered_from: string;
  covered_to: string;
  last_error: string;
  last_run_at: string;
  tables: { name: string; rows: number; bytes: number }[];
}

// User IP locations (offline IP database) and cross-province detection
export interface UserIpItem {
  ip: string;
  kind: 'cn' | 'overseas' | 'reserved' | 'unknown';
  region: string;
  location: string;
  // Cross-check against the optional second IP database: the province it reports,
  // and whether it agrees. '' when no second database is loaded or not applicable.
  alt_region: string;
  check: '' | 'confirmed' | 'conflict' | 'unverified';
  isp: string;
  requests: number;
  first_seen: string;
  last_seen: string;
}

export interface UserIpSummary {
  user_id: number;
  requests: number;
  ip_count: number;
  region_count: number;
  cross_province: boolean;
  cross_confirmed: boolean;
  regions: { region: string; requests: number; ips: number }[];
  ips: UserIpItem[];
  last_seen: string;
}

export interface UserIpResponse {
  total: number;
  total_users: number;
  cross_users: number;
  cross_confirmed_users: number;
  compared_ips: number;
  agreed_ips: number;
  unlocated_ipv6: number;
  truncated: boolean;
  regions: string[];
  ip_database: { v4: boolean; v6: boolean; v4_source: string; v6_source: string; alt: boolean; alt_name: string; alt_built: string };
  page: number;
  page_size: number;
  data: UserIpSummary[];
  cost_ms: number;
}

export interface AccessLog {
  time: string;
  network: string;
  node_id: number;
  user_id: number;
  user_ip: string;
  host: string;
  dest_ip: string;
  dest_port: number;
  time_local: string;
  time_utc: string;
  time_iso: string;
}

export interface LogQueryFilter {
  start_time?: string;
  end_time?: string;
  preset?: string;
  user_id?: number | null;
  user_ip?: string;
  host?: string;
  host_match?: 'exact' | 'subdomain' | 'contains';
  node_id?: number | null;
  network?: string;
  dest_ip?: string;
  dest_port?: number | null;
  sort_by?: string;
  order?: 'asc' | 'desc';
  page?: number;
  page_size?: number;
}

export interface LogQueryResponse {
  total: number;
  page: number;
  page_size: number;
  data: AccessLog[];
  cost_ms: number;
}

export interface DashboardOverview {
  total_requests: number;
  active_users: number;
  unique_ips: number;
  total_hosts: number;
  total_nodes: number;
}

export interface TrendPoint {
  bucket_local: string;
  bucket_utc: string;
  requests: number;
  users: number;
}

export interface HostStatItem {
  rank: number;
  host: string;
  requests: number;
  users: number;
  ips: number;
  last_seen?: string;
}

export interface HostOverview {
  host: string;
  total_requests: number;
  unique_users: number;
  unique_ips: number;
  node_count: number;
  first_seen: string;
  last_seen: string;
}

export interface HostUserItem {
  user_id: number;
  requests: number;
  ip_count: number;
  last_user_ip: string;
  first_seen: string;
  last_seen: string;
  last_node_id: number;
  last_dest_ip: string;
  last_dest_port: number;
}

export interface UserOverview {
  user_id: number;
  total_requests: number;
  host_count: number;
  ip_count: number;
  node_count: number;
  first_seen: string;
  last_seen: string;
}

export interface UserHostItem {
  host: string;
  requests: number;
  last_seen: string;
}

export interface IPOverview {
  user_ip: string;
  total_requests: number;
  user_count: number;
  host_count: number;
  node_count: number;
  first_seen: string;
  last_seen: string;
}

export interface IPUserItem {
  user_id: number;
  requests: number;
  last_seen: string;
}

export interface NodeOverview {
  node_id: number;
  total_requests: number;
  active_users: number;
  unique_ips: number;
  host_count: number;
  first_seen: string;
  last_seen: string;
}

export interface NodeStatItem {
  node_id: number;
  requests: number;
  users: number;
  ips: number;
}

export interface DomainLookupItem {
  user_id: number;
  requests: number;
  ip_count: number;
  first_seen: string;
  last_seen: string;
}

export interface SearchDetectResult {
  query: string;
  type: 'uid' | 'ip' | 'host' | 'unknown';
  target_url: string;
  label: string;
}

export interface AuditLogEntry {
  id: number;
  time: string;
  time_local: string;
  username: string;
  client_ip: string;
  action: string;
  target: string;
  details: string;
  cost_ms: number;
}
