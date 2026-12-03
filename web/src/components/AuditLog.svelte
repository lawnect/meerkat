<script lang="ts">
  import { untrack } from 'svelte';
  import { type FilterFn, createColumnHelper, createTable, renderSnippet } from '@tanstack/svelte-table';
  import * as Alert from '$lib/components/ui/alert/index.js';
  import { Badge } from '$lib/components/ui/badge/index.js';
  import { Button } from '$lib/components/ui/button/index.js';
  import * as Empty from '$lib/components/ui/empty/index.js';
  import * as NativeSelect from '$lib/components/ui/native-select/index.js';
  import { Skeleton } from '$lib/components/ui/skeleton/index.js';
  import * as Tooltip from '$lib/components/ui/tooltip/index.js';
  import { api, errorMessage } from '../api';
  import { csvHref, formatClock, formatDay } from '../format';
  import { translations } from '../i18n.svelte';
  import { ArrowReset20, History20, Warning } from '../icons';
  import type { AuditEvent, AuditPage } from '../types';
  import DataTable from './data-table/DataTable.svelte';
  import DataTablePagination from './data-table/DataTablePagination.svelte';
  import DataTableSearch from './data-table/DataTableSearch.svelte';
  import { features, type DataTableFeatures } from './data-table/features';
  import { urlTableState } from './data-table/urlTable.svelte';
  import CsvDownload from './CsvDownload.svelte';
  import IconButton from './IconButton.svelte';
  import TruncateText from './TruncateText.svelte';

  // 감사 로그. 서버가 거르고 페이지를 나눠 주므로 표는 manualFiltering·manualPagination이고(rowCount는 서버의 total), 페이지가 바뀌면 offset을 바꿔 다시 불러옵니다.
  // 기록은 서버에서 지울 수 없게 막혀 있어 이 화면에도 삭제 기능이 없습니다.
  const t = translations({
    title: 'Audit log',
    search: 'Search by user, target or detail',
    category: 'Category',
    categories: { '': 'All actions', 'session.': 'Sign-in', 'setup.': 'Setup', 'connector.': 'Tunnels', 'service.': 'Services', 'route.': 'Public addresses', 'domain.': 'Domains', 'tunnel.': 'Tunnel address', 'telegram.': 'Telegram', 'alert_rules.': 'Alert rules', 'second_factor.': 'Two-step verification', 'security.': 'Security limits', 'access.': 'Access protection', 'observe.': 'Observe', 'mcp.': 'MCP', 'audit.': 'Audit log' } as Record<string, string>,
    reset: 'Reset filters',
    colTime: 'Time',
    colActor: 'User',
    colAction: 'Action',
    colTarget: 'Target',
    colSource: 'From',
    local: 'Local port',
    system: 'Outlet (automatic)',
    mcp: 'MCP',
    actions: {
      'session.login': 'Signed in', 'session.login_failed': 'Sign-in failed', 'session.second_factor': 'Passed two-step verification', 'session.second_factor_failed': 'Two-step verification failed', 'session.logout': 'Signed out', 'setup.admin_create': 'Created administrator', 'setup.admin_recover': 'Recovered administrator access',
      'connector.create': 'Created tunnel', 'connector.delete': 'Deleted tunnel', 'connector.rename': 'Renamed tunnel', 'connector.describe': 'Changed tunnel description', 'connector.categorize': 'Changed tunnel category', 'connector.category_create': 'Created tunnel category', 'connector.category_rename': 'Renamed tunnel category', 'connector.category_delete': 'Deleted tunnel category', 'connector.token_issue': 'Issued tunnel token', 'connector.token_reset': 'Replaced tunnel token', 'connector.enroll': 'Tunnel connected for the first time', 'connector.enroll_failed': 'Tunnel connection refused',
      'service.create': 'Added service', 'service.update': 'Changed service target', 'service.delete': 'Deleted service',
      'route.create': 'Added public address', 'route.delete': 'Deleted public address', 'address.update': 'Changed shared address',
      'domain.set': 'Set primary domain', 'domain.add': 'Added domain', 'domain.remove': 'Deleted domain', 'domain.mode': 'Changed DNS records mode',
      'tunnel.update': 'Changed tunnel address',
      'telegram.update': 'Saved Telegram settings', 'telegram.test': 'Sent Telegram test', 'telegram.delete': 'Disconnected Telegram', 'alert_rules.update': 'Changed alert rules', 'second_factor.update': 'Changed two-step verification', 'security.rate_limit': 'Changed rate limits', 'security.connection_limits': 'Changed connection limits', 'security.block_rules': 'Changed block rules', 'security.sso': 'Changed SSO settings', 'security.sso_reset': 'Reverted SSO to environment', 'security.access_provider': 'Changed access SSO settings', 'security.access_policies': 'Changed access policies', 'security.access_sessions_revoke': 'Signed everyone out of protected addresses', 'security.admin_sessions_revoke': 'Signed all administrators out', 'security.access_token_create': 'Created access token', 'security.access_token_update': 'Changed access token', 'security.access_token_delete': 'Deleted access token', 'security.client_bans': 'Changed ban settings', 'security.client_ban_release': 'Released banned clients', 'security.tunnel_guard': 'Changed tunnel port protection', 'security.hsts': 'Changed HSTS settings', 'security.admin_access': 'Changed admin console access', 'security.ip_address_create': 'Added IP to address book', 'security.ip_address_update': 'Changed IP in address book', 'security.ip_address_delete': 'Deleted IP from address book', 'mcp.update': 'Changed MCP settings', 'mcp.key_create': 'Issued MCP key', 'mcp.key_delete': 'Deleted MCP key', 'mcp.key_refused': 'MCP key refused',
      'access.login': 'Signed in to a protected address', 'access.login_failed': 'Protected address sign-in failed', 'access.token_failed': 'Access token refused',
      'observe.log_settings': 'Changed log settings',
      'audit.suppressed': 'Audit entries left out',
    } as Record<string, string>,
    empty: 'No matching records',
    loadFailed: (code: string) => `Couldn't load the audit log: ${code}`,
  }, {
    title: '감사 로그',
    search: '사용자, 대상, 내용 검색',
    category: '분류',
    categories: { '': '모든 작업', 'session.': '로그인', 'setup.': '초기 설정', 'connector.': '터널', 'service.': '서비스', 'route.': '공개 주소', 'domain.': '도메인', 'tunnel.': '터널 주소', 'telegram.': 'Telegram', 'alert_rules.': '알림 규칙', 'second_factor.': '2단계 인증', 'security.': '보안', 'access.': '접근 보호', 'observe.': '관찰', 'mcp.': 'MCP', 'audit.': '감사 로그' },
    reset: '필터 초기화',
    colTime: '시각',
    colActor: '사용자',
    colAction: '작업',
    colTarget: '대상',
    colSource: '접속 경로',
    local: '로컬 포트',
    system: 'Outlet 자동 처리',
    mcp: 'MCP',
    actions: {
      'session.login': '로그인', 'session.login_failed': '로그인 실패', 'session.second_factor': '2단계 인증 성공', 'session.second_factor_failed': '2단계 인증 실패', 'session.logout': '로그아웃', 'setup.admin_create': '관리자 생성', 'setup.admin_recover': '관리자 접근 복구',
      'connector.create': '터널 생성', 'connector.delete': '터널 삭제', 'connector.rename': '터널 이름 변경', 'connector.describe': '터널 설명 변경', 'connector.categorize': '터널 카테고리 변경', 'connector.category_create': '터널 카테고리 생성', 'connector.category_rename': '터널 카테고리 이름 변경', 'connector.category_delete': '터널 카테고리 삭제', 'connector.token_issue': '터널 토큰 발급', 'connector.token_reset': '터널 토큰 재발급', 'connector.enroll': '터널 최초 연결', 'connector.enroll_failed': '터널 연결 거부',
      'service.create': '서비스 추가', 'service.update': '서비스 대상 변경', 'service.delete': '서비스 삭제',
      'route.create': '공개 주소 추가', 'route.delete': '공개 주소 삭제', 'address.update': '주소 공유 설정 변경',
      'domain.set': '대표 도메인 설정', 'domain.add': '도메인 추가', 'domain.remove': '도메인 삭제', 'domain.mode': 'DNS 방식 변경',
      'tunnel.update': '터널 주소 변경',
      'telegram.update': 'Telegram 설정 변경', 'telegram.test': 'Telegram 테스트 메시지 전송', 'telegram.delete': 'Telegram 연결 해제', 'alert_rules.update': '알림 규칙 변경', 'second_factor.update': '2단계 인증 설정 변경', 'security.rate_limit': '요청 제한 변경', 'security.connection_limits': '연결 제한 변경', 'security.block_rules': '차단 규칙 변경', 'security.sso': 'SSO 설정 변경', 'security.sso_reset': 'SSO 환경 변수 값 복원', 'security.access_provider': '접근 보호 SSO 설정 변경', 'security.access_policies': '접근 정책 변경', 'security.access_sessions_revoke': '접근 보호 세션 전체 종료', 'security.admin_sessions_revoke': '관리자 세션 전체 종료', 'security.access_token_create': '접근 토큰 생성', 'security.access_token_update': '접근 토큰 변경', 'security.access_token_delete': '접근 토큰 삭제', 'security.client_bans': '클라이언트 차단 설정 변경', 'security.client_ban_release': '클라이언트 차단 해제', 'security.tunnel_guard': '터널 포트 보호 설정 변경', 'security.hsts': 'HSTS 설정 변경', 'security.admin_access': '관리 콘솔 접근 제한 변경', 'security.ip_address_create': 'IP 주소록 항목 추가', 'security.ip_address_update': 'IP 주소록 항목 변경', 'security.ip_address_delete': 'IP 주소록 항목 삭제', 'mcp.update': 'MCP 설정 변경', 'mcp.key_create': 'MCP 키 발급', 'mcp.key_delete': 'MCP 키 삭제', 'mcp.key_refused': 'MCP 키 접속 거부',
      'access.login': '보호 주소 로그인', 'access.login_failed': '보호 주소 로그인 실패', 'access.token_failed': '접근 토큰 거부',
      'observe.log_settings': '기록 설정 변경',
      'audit.suppressed': '생략된 감사 기록',
    },
    empty: '조건에 해당하는 기록이 없습니다',
    loadFailed: (code: string) => `감사 로그를 불러오는 중 오류가 발생했습니다: ${code}`,
  });

  const perPage = 20;
  const categories = ['', 'session.', 'setup.', 'connector.', 'service.', 'route.', 'domain.', 'tunnel.', 'telegram.', 'alert_rules.', 'second_factor.', 'security.', 'access.', 'observe.', 'mcp.', 'audit.'];
  // 검색어·분류·페이지는 주소(?q=&category=&page=)가 단일 출처입니다(urlTableState). 검색어와 분류는 보이지 않는 열의 필터입니다.
  const urlTable = urlTableState({
    filters: [{ param: 'q', column: 'q' }, { param: 'category', column: 'category', allowed: categories.filter(Boolean) }],
    sortable: [],
    defaultSort: [],
    pageSize: perPage,
  });
  const tableState = $derived(urlTable.state);
  const filterValue = (column: string): string => (tableState.columnFilters.find((filter) => filter.id === column)?.value as string | undefined) ?? '';
  const page = $derived(tableState.pagination.pageIndex + 1);
  const action = $derived(filterValue('category'));
  const query = $derived(filterValue('q'));
  const filtered = $derived(tableState.columnFilters.length > 0);
  // CSV 내려받기는 지금의 검색어·분류로 걸러진 모든 기록(페이지 제외)입니다.
  const exportHref = $derived.by(() => {
    const params = new URLSearchParams();
    if (action) params.set('action', action);
    if (query) params.set('q', query);
    return csvHref('/api/v1/audit/export', params);
  });

  let result = $state<AuditPage | null>(null);
  let error = $state('');

  const columnHelper = createColumnHelper<DataTableFeatures, AuditEvent>();
  // 거르는 일은 서버가 하므로 필터 함수는 모든 행을 통과시킵니다.
  const serverFiltered: FilterFn<DataTableFeatures, AuditEvent> = () => true;
  const filterColumn = (id: string) => columnHelper.accessor(() => '', { id, header: () => '', cell: () => '', enableSorting: false, filterFn: serverFiltered });
  const columns = columnHelper.columns([
    columnHelper.accessor((event) => event.created_at, { id: 'time', header: () => t().colTime, cell: ({ row }) => renderSnippet(timeCell, row.original), enableSorting: false }),
    columnHelper.accessor((event) => event.actor_email ?? '', { id: 'actor', header: () => t().colActor, cell: ({ row }) => renderSnippet(actorCell, row.original), enableSorting: false, meta: { class: 'max-w-48' } }),
    columnHelper.accessor((event) => event.action, { id: 'action', header: () => t().colAction, cell: ({ row }) => renderSnippet(actionCell, row.original), enableSorting: false }),
    columnHelper.accessor((event) => event.resource_id, { id: 'target', header: () => t().colTarget, cell: ({ row }) => renderSnippet(targetCell, row.original), enableSorting: false, meta: { class: 'max-w-56' } }),
    columnHelper.display({ id: 'source', header: () => t().colSource, cell: ({ row }) => renderSnippet(sourceCell, row.original), enableSorting: false, meta: { class: 'max-w-44' } }),
    filterColumn('q'),
    filterColumn('category'),
  ]);
  const table = createTable({
    features,
    get data() { return result?.events ?? []; },
    columns,
    getRowId: (event) => event.id,
    manualPagination: true,
    manualFiltering: true,
    get rowCount() { return result?.total; },
    initialState: { columnVisibility: { q: false, category: false } },
    ...urlTable.handlers,
    get state() { return urlTable.state; },
  });

  $effect(() => {
    const params = new URLSearchParams({ limit: String(perPage), offset: String((page - 1) * perPage) });
    if (action) params.set('action', action);
    if (query) params.set('q', query);
    let active = true;
    error = '';
    api<AuditPage>(`/api/v1/audit?${params}`)
      .then((next) => {
        if (!active) return;
        result = next;
        // 범위를 벗어난 페이지 번호는 첫 페이지로 되돌립니다.
        if (next.total > 0 && next.events.length === 0 && untrack(() => page) > 1) table.setPageIndex(0);
      })
      .catch((cause) => { if (active) error = t().loadFailed(errorMessage(cause)); });
    return () => { active = false; };
  });

  const failed = (name: string) => name.endsWith('_failed');
  const clearFilters = (): void => { table.setColumnFilters([]); };
</script>

{#snippet timeCell(event: AuditEvent)}
  <div class="grid gap-0.5 tabular-nums"><span>{formatClock(event.created_at)}</span><span class="text-muted-foreground">{formatDay(event.created_at)}</span></div>
{/snippet}

{#snippet actorCell(event: AuditEvent)}
  <TruncateText text={event.actor_email ?? '—'} />
{/snippet}

{#snippet actionCell(event: AuditEvent)}
  <Tooltip.Root>
    <Tooltip.Trigger class="inline-flex outline-none focus-visible:ring-3 focus-visible:ring-ring/50">
      <Badge variant={failed(event.action) ? 'destructive' : 'secondary'} class="cursor-default select-none">{t().actions[event.action] ?? event.action}</Badge>
    </Tooltip.Trigger>
    <Tooltip.Content class="max-w-sm font-mono">{event.action}{event.detail && Object.keys(event.detail).length ? ` ${JSON.stringify(event.detail)}` : ''}</Tooltip.Content>
  </Tooltip.Root>
{/snippet}

{#snippet targetCell(event: AuditEvent)}
  <TruncateText text={event.resource_id} class="font-mono" />
{/snippet}

{#snippet sourceCell(event: AuditEvent)}
  {#if event.source === 'local'}
    <Badge variant="outline" class="cursor-default select-none">{t().local}</Badge>
  {:else if event.source === 'system'}
    <Badge variant="outline" class="cursor-default select-none">{t().system}</Badge>
  {:else if event.source === 'mcp'}
    <!-- MCP 키로 한 작업: 출처 배지와 접속 주소(로컬 관리 포트면 없음), 키 이름 -->
    <div class="grid gap-0.5">
      <span class="flex min-w-0 items-center gap-1.5"><Badge variant="outline" class="cursor-default select-none">{t().mcp}</Badge>{#if event.ip}<span class="truncate font-mono">{event.ip}</span>{/if}</span>
      {#if typeof event.detail?.mcp_key === 'string'}<TruncateText text={event.detail.mcp_key} class="text-muted-foreground" />{/if}
    </div>
  {:else}
    <div class="grid gap-0.5"><span class="font-mono">{event.ip ?? '—'}</span>{#if event.user_agent}<TruncateText text={event.user_agent} class="text-muted-foreground" />{/if}</div>
  {/if}
{/snippet}

<div class="grid min-w-0 gap-4">
  <div class="flex flex-wrap items-center gap-2" role="search" aria-label={t().search}>
    <DataTableSearch {table} column="q" label={t().search} />
    <NativeSelect.Root class="w-full sm:w-44" aria-label={t().category} bind:value={() => action, (next) => { table.getColumn('category')?.setFilterValue(next || undefined); }}>
      {#each categories as category (category)}
        <NativeSelect.Option value={category}>{t().categories[category]}</NativeSelect.Option>
      {/each}
    </NativeSelect.Root>
    {#if filtered}<IconButton variant="outline" size="icon" label={t().reset} icon={ArrowReset20} onclick={clearFilters} />{/if}
    <CsvDownload href={exportHref} variant="outline" size="icon" class="ms-auto" />
  </div>

  {#if error}
    <Alert.Root variant="destructive"><Warning aria-hidden="true" /><Alert.Description>{error}</Alert.Description></Alert.Root>
  {:else if !result}
    <Skeleton class="h-96 w-full" />
  {:else if result.events.length}
    <DataTablePagination {table} placement="top" />
    <DataTable {table} ariaLabel={t().title} />
    <DataTablePagination {table} />
  {:else}
    <Empty.Root class="border border-dashed bg-card">
      <Empty.Header>
        <Empty.Media variant="icon"><History20 class="size-5" aria-hidden="true" /></Empty.Media>
        <Empty.Title>{t().empty}</Empty.Title>
      </Empty.Header>
      {#if filtered}<Empty.Content><Button variant="outline" onclick={clearFilters}>{t().reset}</Button></Empty.Content>{/if}
    </Empty.Root>
  {/if}
</div>
