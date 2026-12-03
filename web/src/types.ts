export type PageKey = 'overview' | 'connectors' | 'domains' | 'access' | 'observe' | 'diagnostics' | 'settings';
export type AuthMode = 'loading' | 'setup' | 'login' | 'unavailable' | 'dashboard';

// 로그인 화면이 보여 줄 방식(GET /api/v1/setup/status의 sign_in). 공개 관리자 주소에서 SSO가 켜져 있을 때만 sso가 true입니다.
// 누구나 읽는 응답이라 버전과 SSO 공급자 이름은 담지 않습니다.
export interface SignInOptions {
  password: boolean;
  sso: boolean;
  recovery?: boolean; // 로컬 관리 포트(SSH)에서만 true: admin.token으로 관리자 비밀번호를 설정할 수 있음
}

export interface OutletTunnel {
  address: string;
  default_address: string;
  custom: boolean;
}

// wildcard: *.도메인 레코드 하나로 모든 하위 주소를 Outlet으로 보냅니다.
// hosts: 관리 주소와 공개 주소마다 DNS 레코드를 따로 만듭니다(루트나 다른 하위 주소는 다른 서버에 둘 수 있습니다).
export type DomainMode = 'wildcard' | 'hosts';

export interface Outlet {
  domain?: string;
  domains?: string[];
  modes?: Record<string, DomainMode>;
  // 관리 화면과 Connector API 주소. 대표 도메인을 처음 등록할 때 정한 8글자 이름을 씁니다.
  admin_hostname?: string;
  // environment: 환경 변수(MEERKAT_DOMAIN)로 정한 대표 도메인이라 화면에서 바꿀 수 없음.
  domain_source?: 'environment' | 'database';
  // Outlet 프로그램 버전.
  version?: string;
  tunnel?: OutletTunnel;
}

export interface TunnelCheck {
  checked_at: string;
  address: string;
  reachable: boolean;
  error?: string;
  results: Array<{ address: string; reachable: boolean; latency_ms?: number; error?: string }>;
}

export interface DomainDNSCheck {
  checked_at: string;
  records: Array<{ hostname: string; addresses: string[]; error?: string }>;
}

export interface Connector {
  id: string;
  // 설치 명령과 컨테이너 이름에 쓰는 바꿀 수 없는 이름.
  name: string;
  // 화면에 보여줄 이름(최대 64자). 비어 있으면 name을 씁니다.
  display_name?: string;
  // 관리자가 적어 두는 메모. 화면에만 쓰입니다.
  description?: string;
  status: string;
  created_at: string;
  last_seen?: string;
  // Connector가 마지막 하트비트로 알린 릴리스 버전(예: "0.5.1"). 첫 하트비트 전에는 없습니다.
  version?: string;
  // 속한 카테고리(ConnectorCategory.id). 비어 있거나 없으면 미분류입니다.
  category_id?: string;
}

// 터널을 묶는 한 단계짜리 카테고리(폴더). 이름은 대소문자 구분 없이 겹칠 수 없고 32자까지입니다.
export interface ConnectorCategory {
  id: string;
  name: string;
  created_at: string;
}

export interface Target {
  host: string;
  port: number;
}

export interface Service {
  id: string;
  connector_id: string;
  name: string;
  protocol: string;
  target: Target;
  enabled: boolean;
  observed_status: string;
  created_at: string;
  updated_at: string;
}

export interface Route {
  id: string;
  service_id: string;
  kind: string;
  hostname: string;
  enabled: boolean;
  desired_revision: number;
  applied_revision: number;
  last_error?: string;
  created_at: string;
  updated_at: string;
  // 같은 공개 주소를 여러 서비스가 함께 쓸 때의 순서(장애 조치 우선순위, 작을수록 먼저)와 주소의 분산 방식.
  priority: number;
  address_mode: AddressMode;
  address_sticky: boolean;
  address_backends: number;
}

export type AddressMode = 'failover' | 'balance';

export interface ServiceRecord {
  connector: Connector;
  service: Service;
  routes: Route[];
}

export interface DashboardData {
  connectors: Connector[];
  categories: ConnectorCategory[];
  services: Service[];
  routes: Route[];
  records: ServiceRecord[];
  outlet: Outlet;
}

export interface UsageHour {
  hour: string;
  requests: number;
  request_bytes: number;
  response_bytes: number;
  error_responses: number;
}

export interface ConnectorUsage {
  period_hours: number;
  updated_at?: string;
  hours: UsageHour[];
  services: { service_id: string; name: string; requests: number; request_bytes: number; response_bytes: number; error_responses: number }[];
}

export interface EnrollmentToken {
  token: string;
}

export interface TraceSnapshot {
  observed_at: string;
  outlet: { hostname: string; region?: string };
  request: {
    remote_address: string;
    host: string;
    protocol: string;
    method: string;
    forwarded_for?: string;
    forwarded_host?: string;
    forwarded_proto?: string;
    cloudflare_ray?: string;
    cloudflare_colo?: string;
    cloudflare_country?: string;
  };
}

// minute는 대시보드 트래픽만 받습니다(Outlet 전체 합계를 분 단위로 7일 보관).
export type UsageUnit = 'minute' | 'hour' | 'day' | 'month' | 'year';

export interface UsageBucket {
  start: string;
  requests: number;
  request_bytes: number;
  response_bytes: number;
  error_responses: number;
}

export interface UsageSeries {
  unit: UsageUnit;
  updated_at?: string;
  buckets: UsageBucket[];
  // 같은 기간의 터널별 합계. 처리 건수가 많은 순입니다.
  connectors: Array<{
    connector_id: string;
    name: string;
    requests: number;
    request_bytes: number;
    response_bytes: number;
    error_responses: number;
  }>;
}

// 텔레그램 알림과 로그인 2단계 인증 설정(GET /api/v1/alerts).
export interface AlertRules {
  tunnel_down: { enabled: boolean; after_minutes: number };
  service_down: { enabled: boolean; after_minutes: number };
  route_error: { enabled: boolean };
  dns_failure: { enabled: boolean };
  error_spike: { enabled: boolean; threshold_percent: number; min_requests: number };
  login: { enabled: boolean };
  rate_limit: { enabled: boolean; min_blocked: number };
  // 지연 증가(increase_percent 10–1000, min_requests 1–1,000,000), 디스크·메모리 여유(min_free_percent 1–50), 터널 불안정(min_reconnects 2–100).
  latency: { enabled: boolean; increase_percent: number; min_requests: number };
  outlet_restart: { enabled: boolean };
  disk_low: { enabled: boolean; min_free_percent: number };
  memory_low: { enabled: boolean; min_free_percent: number };
  tunnel_unstable: { enabled: boolean; min_reconnects: number };
}

export interface AlertEvent {
  id: number;
  kind: keyof AlertRules | string;
  subject: string;
  message: string;
  opened_at: string;
  resolved_at?: string | null;
  sent: boolean;
  error?: string;
}

export interface AlertSettings {
  // source: 관리 화면에서 저장한 값(database), 환경 변수(environment), 없음(default). environment: 환경 변수에 봇이 있는지.
  telegram: { configured: boolean; enabled: boolean; chat_id: string; token_hint: string; verified_at?: string | null; source: SettingSource; environment: boolean };
  rules: AlertRules;
  events: AlertEvent[];
  login_second_factor: boolean;
}

// 감사 로그(GET /api/v1/audit). 기록은 지울 수 없습니다.
export interface AuditEvent {
  id: string;
  created_at: string;
  actor_email?: string | null;
  action: string;
  resource_type: string;
  resource_id: string;
  source: 'public' | 'local' | 'system' | 'mcp' | string;
  ip?: string | null;
  user_agent?: string | null;
  detail?: Record<string, unknown> | null;
}

export interface AuditPage {
  events: AuditEvent[];
  total: number;
}

// 요청 제한(GET/PUT /api/v1/security/rate-limit). rps와 burst가 0이면 그 제한은 꺼집니다.
export interface RateBucket {
  rps: number;
  burst: number;
}

export interface RateEndpointRule extends RateBucket {
  host: string;
  path_prefix: string;
  per: 'total' | 'ip';
}

export interface RateLimitSettings {
  enabled: boolean;
  per_ip: RateBucket;
  per_subnet: RateBucket;
  per_address: RateBucket;
  endpoints: RateEndpointRule[];
}

// 연결 제한(GET/PUT /api/v1/security/connection-limits). 0이면 그 제한은 꺼집니다.
export interface HostUpload {
  host: string;
  max_upload_mb: number;
}

// 호스트별 응답 대기 시간(초). 0이면 그 호스트는 기다리는 시간을 제한하지 않습니다.
export interface HostResponseTimeout {
  host: string;
  response_timeout_seconds: number;
}

// 호스트별 최대 요청 시간(분). 0이면 그 호스트는 요청 시간을 제한하지 않습니다.
export interface HostRequestTimeout {
  host: string;
  request_timeout_minutes: number;
}

export interface ConnectionLimits {
  max_upload_mb: number;
  per_ip_concurrent: number;
  total_concurrent: number;
  idle_timeout_seconds: number;
  min_upload_kb_per_second: number;
  hosts: HostUpload[];
  response_timeout_seconds: number; // 서비스가 응답 헤더를 보낼 때까지 기다리는 시간. 0 또는 5–3600, 기본 60
  response_timeouts: HostResponseTimeout[];
  request_timeout_minutes: number; // 요청을 받은 때부터 응답이 끝날 때까지의 상한. 0 또는 1–1440, 기본 60. 업그레이드(WebSocket) 이후의 연결은 제외
  request_timeouts: HostRequestTimeout[];
}

// 관리 콘솔 접근 제한(GET/PUT /api/v1/security/admin-access). 켜져 있으면 공개 관리 주소의 콘솔은 허용 대역에서만 열립니다.
export interface AdminAccessSettings {
  restricted: boolean;
  allowed: string[];
  allowed_tags: string[]; // 이 태그가 붙은 IP 주소록 항목도 허용(최대 20개, 있는 태그만)
}

// client와 client_range는 공개 주소로 접속했을 때만 있고, client_shared는 그 주소가 프록시·사설망·CDN 주소로 보일 때 참이며, lifted는 MEERKAT_ADMIN_IP_LIMIT=false로 제한이 해제된 상태, damaged는 저장값을 읽지 못해 공개 주소의 콘솔을 닫은 상태입니다.
export interface AdminAccessView extends AdminAccessSettings {
  client: string | null;
  client_range: string | null;
  client_shared: boolean;
  lifted: boolean;
  damaged: boolean;
}

// IP 주소록(GET/POST /api/v1/security/ip-addresses, PUT·DELETE …/{id}). IP·CIDR마다 메모와 태그를 달고,
// 접근 정책의 접속 IP 조건과 관리 콘솔 접근 제한(allowed_tags)이 태그로 그 태그가 붙은 모든 항목을 가리킵니다.
export interface IpAddressEntry {
  id: string;
  range: string; // 서버가 정리한 형태: 단일 주소는 접두어 없이, 범위는 호스트 비트를 지운 CIDR
  note: string; // 최대 100자
  tags: string[]; // 최대 10개, 1–32자, 쉼표 없이, IP·CIDR로 읽히지 않는 이름. 대소문자 무시하고 한 번씩
}

export type IpAddressInput = Omit<IpAddressEntry, 'id'>;

// 태그별 항목 수와 그 태그를 쓰는 곳(정책 이름, 관리 콘솔 접근 제한).
export interface IpTagUse {
  name: string;
  count: number;
  policies: string[];
  admin_access: boolean;
}

export interface IpAddressesView {
  entries: IpAddressEntry[];
  tags: IpTagUse[]; // 이름순
  damaged: boolean; // 저장된 주소록을 읽지 못함(태그가 어떤 주소에도 맞지 않음)
}

// HSTS(GET/PUT /api/v1/security/hsts). 켜져 있으면 공개 주소의 HTTPS 응답에 max-age 1년을 붙입니다.
export interface HstsSettings {
  enabled: boolean;
}

// 차단 규칙(GET/PUT /api/v1/security/block-rules). 조건 중 하나라도 맞는 요청은 403으로 거부합니다.
export type BlockOperator = 'equals' | 'starts_with' | 'ends_with' | 'contains' | 'matches';

export interface BlockCondition {
  operator: BlockOperator;
  value: string; // equals·starts_with는 /로 시작, matches는 RE2 정규식(대소문자 구분 안 함), 512바이트 이하
}

export interface BlockRule {
  id: string; // 새 규칙은 '', 서버가 부여합니다
  name: string; // 1–64자
  enabled: boolean;
  hosts: string[]; // 호스트 이름. []이면 모든 공개 주소
  conditions: BlockCondition[]; // 1–50개. 하나라도 맞으면 차단합니다
  ban: boolean; // 맞은 요청을 보낸 클라이언트를 차단 시간(ClientBanSettings.minutes) 동안 모든 요청에서 거부합니다
}

export interface BlockRulesView {
  rules: BlockRule[];
  defaults?: BlockRule[]; // 현재 서버의 기본 규칙. 이전 서버는 이 필드가 없습니다. PUT 본문에는 보내지 않습니다.
  hits: Record<string, number>; // 규칙 id별로 Outlet 시작 이후 차단한 요청 수. 없는 id도 있습니다
  addresses: string[]; // 규칙을 한정할 수 있는 공개 주소(호스트 이름), 정렬됨
}

// 차단된 클라이언트(GET /api/v1/security/client-bans?page&per_page&q, PUT은 설정, POST …/release). 차단은 Outlet 메모리에만 있어 재시작하면 사라집니다.
// 클라이언트는 IPv4 주소 하나, IPv6는 /64 대역입니다.
export interface ClientBanSettings {
  minutes: number; // 1–10080
  exempt: string[]; // 차단하지 않을 IP 또는 CIDR 범위, 0–50개
}

export interface ClientBan {
  client: string; // IPv4 주소 또는 IPv6 /64 대역("2001:db8:1:2::/64"). 해제할 때도 이 값을 그대로 보냅니다
  rule: string; // 차단한 규칙의 id. 지워진 규칙일 수 있습니다
  host: string; // 차단하게 된 요청의 주소와 경로(512바이트까지)
  path: string;
  since: string; // RFC 3339
  until: string; // RFC 3339
  hits: number; // 차단한 뒤 거부한 요청 수
}

export interface ClientBansView {
  settings: ClientBanSettings;
  total: number; // 검색에 맞는 전체 수
  bans: ClientBan[]; // 최근에 차단한 순서
}

// 터널 포트 보호(GET/PUT /api/v1/security/tunnel-guard). limited는 알려진 커넥터를 제한 없이, 그 밖의 주소는 한도 안에서 받고,
// strict는 알려진 커넥터와 허용 범위만 받습니다.
export type TunnelGuardMode = 'limited' | 'strict';

export interface TunnelGuardSettings {
  mode: TunnelGuardMode;
  allowed: string[]; // 항상 받을 IP 또는 CIDR 범위, 0–50개
}

export interface TunnelGuardView {
  settings: TunnelGuardSettings;
  // Outlet 시작 이후의 누계. active는 지금 열린 연결 수입니다
  stats: { active: number; accepted: number; refused: { rate: number; busy: number; idle: number; strict: number } };
  connectors: Array<{ client: string; last_seen: string }>; // 인증된 커넥터 API 요청이 최근 15분 안에 있었던 주소, 최근 순서
  // 여러 클라이언트가 함께 쓸 수 있어 알려진 주소로 등록하지 않은 주소. 이전 서버에는 없을 수 있습니다
  warnings?: Array<{ code: 'shared_address'; client: string; last_seen: string }>;
}

// OpenID Connect 로그인(GET/PUT /api/v1/security/sso). 클라이언트 시크릿은 응답에 없고, PUT에서 비우면 저장된 값을 유지합니다.
// 설정값의 출처. 관리 화면에서 저장한 값이 환경 변수보다 우선합니다.
export type SettingSource = 'database' | 'environment' | 'default';

export interface SsoSettings {
  enabled: boolean;
  label: string; // 32자 이하, 로그인 버튼에 표시
  issuer: string; // https URL, 끝에 / 없음
  client_id: string;
  client_secret_set: boolean;
  client_secret_hint: string; // 끝 4자. 짧거나 없으면 ''
  scopes: string[]; // 항상 'openid' 포함
  groups_claim: string; // 기본 'groups'
  allowed_users: string[]; // 이메일 또는 '@도메인'
  allowed_groups: string[];
  password_login: boolean; // 공개 주소에서 비밀번호 로그인 허용
  redirect_uri: string; // 공급자에 등록할 주소
  post_logout_redirect_uri: string; // 공급자에 등록할 로그아웃 후 리디렉션 주소
  available: boolean; // 도메인(관리자 호스트)이 생기기 전에는 false(redirect_uri는 '')
  source: SettingSource;
  environment: boolean; // 환경 변수에 SSO 설정이 있는지. 있으면 source도 environment이고 관리 화면에서 바꿀 수 없습니다
}

// 접근 보호용 OpenID Connect 공급자(GET/PUT /api/v1/security/access-provider). 관리자 SSO와 별개이며, 클라이언트 시크릿은 응답에 없고 PUT에서 비우거나 생략하면 저장된 값을 유지합니다.
export interface AccessProviderView {
  enabled: boolean;
  issuer: string; // https URL, 끝에 / 없음
  client_id: string;
  client_secret_set: boolean;
  client_secret_hint: string; // 끝 4자. 짧거나 없으면 ''
  scopes: string[]; // 항상 'openid' 포함
  groups_claim: string; // 기본 'groups'
  session_hours: number; // 1–720. 보호된 주소에서 로그인이 유지되는 시간
  redirect_uri: string; // 공급자에 등록할 주소(https://<관리자 호스트>/api/v1/access/callback)
  available: boolean; // 도메인(관리자 호스트)이 생기기 전에는 false(redirect_uri는 '')
}

// 접근 정책(GET/PUT /api/v1/security/access-policies). 정책은 목록 순서대로 확인하며, 요청에 처음 일치하는 활성화된 정책 하나가 적용됩니다.
export type AccessAction = 'allow' | 'bypass' | 'block'; // 로그인 후 허용 대상만 / 로그인 없이 누구나 / 모두 거부
export const accessMethods = ['GET', 'POST', 'PUT', 'PATCH', 'DELETE', 'OPTIONS'] as const; // 정책을 한정할 수 있는 메서드. GET은 HEAD 포함
export type AccessMethod = (typeof accessMethods)[number];

// 정책의 조건 한 줄. 요청의 field를 operator로 values와 비교해 값 중 하나라도 맞으면(not이면 하나도 맞지 않으면) 성립합니다.
// path: equals·starts_with·ends_with·contains·matches, 값 1–50개. method: in, accessMethods 중 하나 이상(GET은 HEAD 포함).
// client_ip: in, IP 주소록 태그(최대 20개)와 IP·CIDR(최대 50개). token: any(유효한 토큰, 값 없음) 또는 in(토큰 ID).
export type AccessConditionField = 'path' | 'method' | 'client_ip' | 'token';
export interface AccessCondition {
  field: AccessConditionField;
  operator: BlockOperator | 'in' | 'any';
  not: boolean;
  values: string[];
}

export interface AccessPolicy {
  id: string; // 새 정책은 '', 서버가 부여합니다
  name: string; // 1–64자
  enabled: boolean;
  action: AccessAction;
  hosts: string[]; // 호스트 이름 또는 '*.도메인', 1개 이상
  conditions: AccessCondition[]; // 최대 20줄. 모두 성립하는 요청에 적용하며, 없으면 호스트의 모든 요청에 적용합니다
  // 아래는 allow일 때만 의미가 있고, 서버는 bypass·block이면 비웁니다.
  allow_everyone: boolean; // 접근 보호 SSO로 로그인한 모든 사용자. 켜면 사용자·그룹·관리자 허용은 비웁니다
  allowed_users: string[]; // 이메일 또는 '@도메인', 소문자
  allowed_groups: string[]; // 사용자와 그룹을 모두 지정하면 둘 다 맞아야 합니다
  allow_admins: boolean; // Meerkat 관리자의 이메일도 허용. allow에는 전체·사용자·그룹·관리자 중 하나가 필요합니다
}

// 접근 토큰(GET/POST /api/v1/security/access-tokens, PUT·DELETE …/{id}). 로그인할 수 없는 클라이언트가
// X-Meerkat-Access-Token 헤더에 값을 보내면, 토큰의 이용 범위(주소, IP 대역) 안에서 그 토큰이 필요한 정책에 해당합니다.
export interface AccessToken {
  id: string;
  name: string; // 1–64자
  hosts: string[]; // 쓸 수 있는 주소: 호스트 이름 또는 '*.도메인', 1–100개
  ranges: string[]; // 쓸 수 있는 클라이언트 IP 대역(CIDR, 단일 주소는 /32·/128로 저장), 비어 있으면 모든 IP. 0–50개
  created_at: string; // RFC 3339
  expires_at: string; // RFC 3339, ''이면 만료 없음
  last_used_at: string; // RFC 3339, ''이면 사용 기록 없음
  policies: Array<{ id: string; name: string }>; // 이 토큰을 지정했거나, 모든 토큰을 받으면서 주소가 겹치는 정책
}

// 관찰 화면(/api/v1/observe/…). 접근 정책이 판정한 요청 수: 통과는 우회, 또는 정책이 받는 세션·토큰,
// 로그인 요구는 로그인으로 보낸 요청(브라우저가 아니면 401), 거부는 차단, 정책이 들이지 않는 세션·토큰, 접근 보호 SSO 비활성화입니다.
export interface AccessCounts {
  passed: number;
  challenged: number;
  denied: number;
}

// GET /api/v1/observe/access-metrics?unit&from&to&tz. 요청 사용량(UsageSeries)과 같은 방식으로 기간을 단위에 맞춥니다.
export interface AccessMetrics {
  unit: UsageUnit;
  buckets: Array<AccessCounts & { start: string }>; // 기간의 모든 구간, 오래된 것부터 (0으로 채움, RFC 3339)
  policies: Record<string, AccessCounts>; // 정책 ID별 기간 합계. 지워진 정책도 남습니다
}

// GET /api/v1/observe/latency?unit&from&to&tz. 기간을 단위에 맞추는 방식은 access-metrics와 같습니다.
// Outlet 처리(outlet)는 요청을 받은 뒤 서비스로 보낼 연결을 확보하기까지, 업스트림 응답(upstream)은 요청을 보낸 뒤 응답의 첫 바이트까지(터널 왕복과 앱의 처리 포함)입니다.
// Outlet이 거부했거나 전달하지 못한 요청은 재지 않습니다. 시간별 분포를 400일 보관하고, 백분위수는 분포의 구간에서 추정한 값입니다.
export interface LatencyStats {
  count: number; // 잰 요청 수
  avg_ms: number;
  p50_ms: number;
  p95_ms: number;
  p99_ms: number; // 밀리초(실수). Outlet 처리는 1ms보다 훨씬 짧은 경우가 많습니다
}

export interface LatencySeries {
  unit: UsageUnit;
  buckets: Array<{ start: string; outlet: LatencyStats; upstream: LatencyStats }>; // 기간의 모든 구간, 오래된 것부터 (잰 요청이 없으면 0, RFC 3339)
  outlet: LatencyStats; // 기간 전체
  upstream: LatencyStats;
}

// 기록은 접근(access), 실패(failure), 요청(request) 세 가지이며, 각각 별도 파일과 설정을 가집니다.
// GET·PUT /api/v1/observe/access-log, /api/v1/observe/failure-log, /api/v1/observe/request-log. 기록은 처음에는 꺼져 있습니다.
export interface LogSettings {
  enabled: boolean;
  max_mib: number; // 16–4096. 파일 크기 상한, 넘으면 오래된 기록부터 지웁니다
  retention_days: number; // 1–365
}

export interface LogView<Entry> {
  settings: LogSettings;
  available: boolean; // 기록 파일을 열었는지. false이면 켤 수 없습니다(409 log_unavailable)
  size_bytes: number;
  dropped: number; // Outlet 시작 이후 대기열이 넘쳐 기록하지 못한 수
  suppressed: number; // Outlet 시작 이후 클라이언트별 분당 한도를 넘어 기록하지 않고 세기만 한 반복 요청 수
  total: number; // 필터에 맞는 전체 수
  entries: Entry[]; // 최신순
}

// 거부·로그인 요구는 모두, 통과는 로그인한 사용자나 토큰으로 들어온 것만 남깁니다.
export type AccessDecision = keyof AccessCounts;
export const accessDecisions = ['passed', 'challenged', 'denied'] as const satisfies readonly AccessDecision[];
// who 필터: 사용자·토큰을 밝힌 요청(named, 눈여겨볼 기록)과 익명 요청(anonymous, 반복 기록).
export const accessRequesters = ['named', 'anonymous'] as const;
export type AccessRequester = (typeof accessRequesters)[number];
// Additive request evidence is optional for older logs and older backends.
export interface LogEvidence {
  request_id?: string;
  escaped_path?: string;
  path_truncated?: boolean;
  escaped_path_truncated?: boolean;
}
export interface AccessLogEntry extends LogEvidence {
  id: number;
  at: string; // RFC 3339
  host: string;
  method: string;
  path: string; // 쿼리 없이, 512바이트까지
  client: string; // 클라이언트 IP
  policy: string; // 정책 ID
  decision: AccessDecision;
  reason: string; // bypass·session(통과), no_session(로그인 요구), blocked·not_allowed·token_*·unavailable(거부)
  email: string;
  token: string; // 토큰 ID
  routine: boolean; // 이메일도 토큰도 없는 익명 요청. 누구나 마음대로 만들 수 있어 한도와 삭제 순서에서 뒤로 밀립니다
}

// 공개 주소로 온 요청 중 실패했거나, 앱에 닿기 전에 Outlet이 거절했거나, 최대 요청 시간에 Outlet이 끊은 것.
// 서비스 쪽 문제(눈여겨볼 기록)와 Outlet이 규칙에 따라 거부하거나 끊은 요청(누구나 만들 수 있는 반복 기록)으로 나뉩니다.
export const serviceCauses = ['app_error', 'unreachable', 'timeout', 'no_service'] as const;
export const refusedCauses = ['rate_limited', 'blocked', 'trapped', 'banned', 'too_long', 'too_large', 'busy', 'time_limit'] as const;
export const failureCauses = [...serviceCauses, ...refusedCauses] as const;
export type FailureCause = (typeof failureCauses)[number];
// cause 필터는 원인 하나 외에 묶음 service(서비스 오류 전체), refused(Outlet 제한 전체: 거부와 최대 요청 시간 종료)도 받습니다.
export const failureCauseGroups = ['service', 'refused'] as const;
export interface FailureLogEntry extends LogEvidence {
  id: number;
  at: string;
  host: string;
  method: string;
  path: string;
  client: string;
  cause: FailureCause;
  status: number; // 클라이언트가 받은 상태 코드
  service: string; // 서비스 이름, 없으면 ''
  duration_ms: number;
  block_rule?: string;
  routine: boolean; // Outlet이 거부한 원인(rate_limited·blocked·trapped·banned·too_long·too_large·busy)이면 true
}

// 요청 기록: 공개 주소로 온 모든 요청(Outlet이 거부한 요청 포함). GET·PUT /api/v1/observe/request-log, 통계는 GET …/top.
// class 필터는 상태 코드의 종류입니다.
export const requestClasses = ['1xx', '2xx', '3xx', '4xx', '5xx'] as const;
export type RequestClass = (typeof requestClasses)[number];
export interface RequestLogEntry extends LogEvidence {
  id: number;
  at: string;
  host: string;
  method: string;
  path: string; // 쿼리 없이, 512바이트까지
  client: string;
  source: string; // 기록 한도와 통계가 클라이언트를 세는 단위: IPv4 주소, IPv6는 /56
  status: number; // 클라이언트가 받은 상태 코드. 업그레이드(웹소켓)는 101, 클라이언트가 끊으면 499
  cause: FailureCause | ''; // Outlet이 거부했거나 서비스가 실패한 요청의 원인(실패 요청과 같은 값). 아니면 ''
  service: string; // 응답했거나 마지막으로 시도한 서비스 이름, 없으면 ''
  duration_ms: number;
  outlet_us: number; // Outlet 처리 시간(마이크로초). 전달하지 않은 요청은 0
  upstream_us: number; // 업스트림 응답 시간(마이크로초). 전달하지 않은 요청은 0
  bytes: number; // 클라이언트에 보낸 응답 본문 바이트
  agent: string; // User-Agent, 256바이트까지
  access_decision?: AccessDecision | '';
  access_reason?: string;
  access_policy?: string;
  block_rule?: string;
  routine: boolean; // 4xx이면 true(누구나 마음대로 만들 수 있어 한도와 삭제 순서에서 뒤로 밀립니다)
}

// GET /api/v1/observe/request-log/top: 요청 기록에 남아 있는 요청을 엔드포인트(주소+경로) 또는 클라이언트별로 묶은 통계.
export const requestTopPeriods = ['1h', '24h', '7d', '30d', 'all'] as const;
export type RequestTopPeriod = (typeof requestTopPeriods)[number];
export const requestTopSorts = ['requests', 'client_errors', 'server_errors', 'distinct', 'last_at'] as const;
export type RequestTopSort = (typeof requestTopSorts)[number];
export interface RequestTopRow {
  host?: string; // by=endpoint
  path?: string; // by=endpoint
  client?: string; // by=client
  requests: number;
  client_errors: number; // 4xx
  server_errors: number; // 5xx
  distinct: number; // by=endpoint는 서로 다른 클라이언트 수, by=client는 서로 다른 엔드포인트 수
  last_at: string;
}
export interface RequestTopView {
  settings: LogSettings;
  available: boolean;
  from: string | null; // 기간의 시작(all이면 null)
  total: number; // 묶음 수
  rows: RequestTopRow[];
}

export interface AccessTokensView {
  tokens: AccessToken[]; // 만든 순서
  addresses: string[]; // 토큰을 한정할 수 있는 공개 주소(호스트 이름), 정렬됨
}

// POST 본문. PUT은 expires_days 없이 같은 모양이며 값은 바뀌지 않습니다.
export interface AccessTokenInput {
  name: string;
  hosts: string[];
  ranges: string[];
  expires_days?: number; // 0이면 만료 없음, 1–3650
}

// POST 응답. value는 이때 한 번만 보여 줍니다.
export interface CreatedAccessToken {
  token: AccessToken;
  value: string;
}

// MCP(GET/PUT /api/v1/mcp, POST /api/v1/mcp/keys, DELETE /api/v1/mcp/keys/{id}). AI 클라이언트가 /mcp로 접속해
// 키를 발급한 관리자의 권한으로 콘솔의 기능(관리자 로그인 보안·MCP 자체·파일 내려받기 제외)을 씁니다.
export type McpAccess = 'read' | 'write';
export interface McpKey {
  id: string;
  name: string; // 1–64자
  access: McpAccess; // read: 조회 도구만, write: 모든 도구
  ranges: string[]; // 접속을 허용하는 클라이언트 IP 대역(1–20개, IPv4 /16·IPv6 /48보다 좁게)
  created_by: string; // 발급한 관리자의 이메일. 키는 이 관리자의 권한으로 동작
  created_at: string; // RFC 3339
  expires_at: string; // RFC 3339, 발급 후 최대 24시간
  last_used_at: string | null;
  expired: boolean;
}
export interface McpView {
  available: boolean; // 환경 변수 MEERKAT_MCP=true. 아니면 콘솔에서 켤 수 없음
  enabled: boolean; // 콘솔의 스위치. available과 함께 참이어야 동작
  endpoint: string | null; // 관리 주소의 /mcp, 도메인 전에는 null
  keys: McpKey[]; // 최신순, 만료 후 7일까지 표시
  client: string | null;
  client_range: string | null;
  client_shared: boolean;
  max_keys: number;
  max_hours: number;
  tools: { read: number; write: number };
}
export interface McpKeyInput {
  name: string;
  access: McpAccess;
  ranges: string[];
  hours: number; // 1–24
}
export interface CreatedMcpKey {
  key: McpKey;
  value: string;
}

export interface AccessPoliciesView {
  policies: AccessPolicy[];
  addresses: string[]; // 정책을 한정할 수 있는 공개 주소(호스트 이름), 정렬됨
  damaged?: boolean; // 저장된 정책이 검사를 통과하지 못해, 지정한 주소(읽을 수 없으면 모든 공개 주소)를 차단 중. 다시 저장하면 해제
  revision?: string; // 이 목록의 revision. PUT에 함께 보내면 그사이 바뀐 경우 409 access_policies_changed
}
