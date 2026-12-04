<script lang="ts">
  import { onMount, tick } from 'svelte';
  import * as Alert from '$lib/components/ui/alert/index.js';
  import * as AlertDialog from '$lib/components/ui/alert-dialog/index.js';
  import { Badge } from '$lib/components/ui/badge/index.js';
  import { Button } from '$lib/components/ui/button/index.js';
  import * as Card from '$lib/components/ui/card/index.js';
  import * as Dialog from '$lib/components/ui/dialog/index.js';
  import * as Empty from '$lib/components/ui/empty/index.js';
  import * as Field from '$lib/components/ui/field/index.js';
  import { Input } from '$lib/components/ui/input/index.js';
  import * as Item from '$lib/components/ui/item/index.js';
  import * as RadioGroup from '$lib/components/ui/radio-group/index.js';
  import { Separator } from '$lib/components/ui/separator/index.js';
  import { Skeleton } from '$lib/components/ui/skeleton/index.js';
  import { Spinner } from '$lib/components/ui/spinner/index.js';
  import { Switch } from '$lib/components/ui/switch/index.js';
  import * as Table from '$lib/components/ui/table/index.js';
  import { toast } from 'svelte-sonner';
  import { api, errorMessage } from '../api';
  import { copyToClipboard } from '../toast.svelte';
  import { intlLocale, translations } from '../i18n.svelte';
  import { Add12, ArrowUndo, Bot20, Copy, Save, Warning } from '../icons';
  import type { CreatedMcpKey, McpAccess, McpKey, McpKeyInput, McpView } from '../types';
  import CopyText from './CopyText.svelte';
  import IconButton from './IconButton.svelte';
  import InfoTooltip from './InfoTooltip.svelte';
  import TagInput from './TagInput.svelte';

  // 설정 > MCP 탭. 위 카드는 MCP 활성화 스위치(되돌리기·저장으로 반영)와 엔드포인트, 아래 카드는 MCP 키 목록과 발급·상세 대화상자입니다.
  // 환경 변수 MEERKAT_MCP=true가 없으면(available=false) 스위치를 켤 수 없고, 환경 변수 설정 방법을 안내합니다. 키는 그래도 보여 주고 삭제할 수 있습니다.
  // 키 값은 발급 직후 대화상자에만 한 번 보여 주고(Claude Code 명령과 JSON 설정 포함), 대화상자가 닫히면 지웁니다. 서버에는 해시만 남습니다.
  // 키는 바꿀 수 없으므로 행을 누르면 상세 대화상자가 열리고, 삭제는 그 안에서 확인 후 합니다.
  const t = translations({
    title: 'MCP',
    tip: 'AI clients such as Claude Code and Cursor connect to this Outlet\'s MCP endpoint with a key and use the console\'s functions with the permissions of the administrator who issued the key. Administrator sign-in security (SSO, login codes, Telegram, admin console access, ending sessions, switching off the sign-in alert), the primary domain, the limits that apply to the admin console, and MCP settings can\'t be changed over MCP, and files can\'t be downloaded. Every change is recorded in the audit log with source MCP and the key name.',
    enable: 'Enable MCP',
    toolCount: (read: number, write: number) => `${read} read tools, ${write} tools in all`,
    unavailable: 'MCP is disabled by the environment. To use it, set MEERKAT_MCP=true in compose.env and run docker compose up -d again. A compose.outlet.yaml from before 0.11.0 doesn\'t pass this value: replace it with the release\'s file, or add MEERKAT_MCP to the Outlet\'s environment in your own Compose file.',
    endpoint: 'Endpoint',
    endpointTip: 'Register this URL in the AI client with the key in the Authorization header. On the public admin address, admin console access limits also apply.',
    revert: 'Revert',
    save: 'Save',
    saving: 'Saving…',
    saved: 'Saved',
    keys: 'MCP keys',
    keysTip: 'A key works with the permissions of the administrator who issued it, only from its allowed IPs, for up to 24 hours. Its value is shown only once, when it is issued. Whatever ends the administrator\'s sessions, such as signing everyone out, also deletes their keys.',
    needsEnvironment: 'Keys can be issued after MEERKAT_MCP=true is set',
    needsEnable: 'Keys can be issued after MCP is enabled',
    issue: 'Issue key',
    name: 'Name',
    access: 'Permission',
    accessLabels: { read: 'Read only', write: 'Read and change' } as Record<McpAccess, string>,
    accessHints: { read: (n: number) => `Read tools only (${n})`, write: (n: number) => `All tools (${n}), changes recorded in the audit log` } as Record<McpAccess, (n: number) => string>,
    allowedIps: 'Allowed IPs',
    expires: 'Expires',
    lastUsed: 'Last used',
    neverUsed: 'Never used',
    expired: 'Expired',
    noKeys: 'No MCP keys',
    issueTitle: 'Issue MCP key',
    keyName: 'Key name',
    keyNamePlaceholder: 'Claude Code on a laptop',
    scope: 'Scope',
    addCurrent: 'Add current IP',
    ipHint: 'IPv4 or IPv6 addresses or CIDR (IPv4 /16, IPv6 /48 or longer), up to 20',
    needsRange: 'Enter at least one allowed IP.',
    shared: 'The current IP looks like a proxy, a private network or a CDN rather than your own. Allowing it lets in every client that comes through it.',
    validity: 'Validity',
    hours: (n: number) => (n === 1 ? '1 hour' : `${n} hours`),
    issuing: 'Issuing…',
    issuedTitle: 'MCP key issued',
    shownOnce: 'This value is shown only once. Copy it and keep it somewhere safe.',
    keyValue: 'Key',
    claudeCode: 'Claude Code',
    claudeCodeNoun: 'Claude Code command',
    jsonConfig: 'Other MCP clients (JSON)',
    jsonNoun: 'JSON configuration',
    copyLabel: (noun: string) => `Copy ${noun}`,
    done: 'Done',
    cancel: 'Cancel',
    close: 'Close',
    issuedBy: 'Issued by',
    issuedAt: 'Issued',
    delete: 'Delete',
    deleteTitle: 'Delete this key?',
    deleted: 'Deleted',
    invalid: 'Check the values: the name can be up to 64 characters, allowed IPs are 1–20 addresses or CIDR ranges (IPv4 /16, IPv6 /48 or longer), and the validity is 1–24 hours.',
    tooMany: 'Up to 20 unexpired keys can be issued. Delete a key first.',
    mcpUnavailable: 'MCP is disabled by the environment.',
    mcpDisabled: 'Enable MCP first.',
    sessionRequired: 'Sign in with an administrator account to issue keys.',
    failed: (code: string) => `Couldn't issue: ${code}`,
    saveFailed: (code: string) => `Couldn't save: ${code}`,
    deleteFailed: (code: string) => `Couldn't delete: ${code}`,
    loadFailed: (code: string) => `Couldn't load MCP settings: ${code}`,
  }, {
    title: 'MCP',
    tip: 'Claude Code, Cursor 등 AI 클라이언트가 키를 사용해 이 Outlet의 MCP 엔드포인트에 접속하며, 키를 발급한 관리자의 권한으로 콘솔 기능을 사용합니다. 관리자 로그인 보안(SSO, 로그인 보안 코드, Telegram, 관리 콘솔 접근 제한, 세션 종료, 로그인 알림 끄기), 주 도메인, 관리 콘솔에 적용되는 제한, MCP 설정은 MCP로 변경할 수 없으며 파일 내려받기도 지원하지 않습니다. 모든 변경 사항은 출처 MCP와 키 이름으로 감사 로그에 기록됩니다.',
    enable: 'MCP 활성화',
    toolCount: (read: number, write: number) => `조회 도구 ${read}개, 전체 도구 ${write}개`,
    unavailable: 'MCP가 환경 변수로 비활성화되어 있습니다. 사용하려면 compose.env에 MEERKAT_MCP=true를 설정하고 docker compose up -d를 다시 실행하십시오. 0.11.0 이전의 compose.outlet.yaml은 이 값을 전달하지 않으므로 릴리스의 파일로 교체하거나, 직접 관리하는 Compose 파일의 Outlet 환경 변수에 MEERKAT_MCP를 추가하십시오.',
    endpoint: '엔드포인트',
    endpointTip: 'AI 클라이언트에 이 URL을 등록하고 Authorization 헤더에 키를 지정하십시오. 공개 관리 주소에서는 관리 콘솔 접근 제한도 함께 적용됩니다.',
    revert: '변경 취소',
    save: '저장',
    saving: '저장 중…',
    saved: '저장되었습니다',
    keys: 'MCP 키',
    keysTip: '키는 발급한 관리자의 권한으로, 허용 IP에서만, 최대 24시간 동안 사용할 수 있습니다. 키 값은 발급할 때 한 번만 표시됩니다. 관리자 세션 전체 종료 등으로 발급한 관리자의 세션이 종료되면 키도 함께 삭제됩니다.',
    needsEnvironment: 'MEERKAT_MCP=true 설정 후 키 발급 가능',
    needsEnable: 'MCP 활성화 후 키 발급 가능',
    issue: '키 발급',
    name: '이름',
    access: '권한',
    accessLabels: { read: '조회 전용', write: '조회 및 변경' },
    accessHints: { read: (n: number) => `조회 도구만 사용(${n}개)`, write: (n: number) => `전체 도구 사용(${n}개), 변경 사항은 감사 로그에 기록` },
    allowedIps: '허용 IP',
    expires: '만료',
    lastUsed: '마지막 사용',
    neverUsed: '사용 기록 없음',
    expired: '만료됨',
    noKeys: 'MCP 키가 없습니다',
    issueTitle: 'MCP 키 발급',
    keyName: '키 이름',
    keyNamePlaceholder: '노트북 Claude Code',
    scope: '이용 범위',
    addCurrent: '현재 IP 추가',
    ipHint: 'IPv4·IPv6 주소 또는 CIDR(IPv4 /16, IPv6 /48 이상), 최대 20개',
    needsRange: '허용 IP를 하나 이상 입력하십시오.',
    shared: '현재 접속 IP가 본인 주소가 아닌 프록시, 사설망 또는 CDN의 주소로 보입니다. 이 주소를 허용하면 같은 경로로 들어오는 모든 클라이언트가 허용됩니다.',
    validity: '유효 기간',
    hours: (n: number) => `${n}시간`,
    issuing: '발급 중…',
    issuedTitle: 'MCP 키가 발급되었습니다',
    shownOnce: '이 값은 지금만 표시됩니다. 복사하여 안전한 곳에 보관하십시오.',
    keyValue: '키',
    claudeCode: 'Claude Code',
    claudeCodeNoun: 'Claude Code 명령',
    jsonConfig: '기타 MCP 클라이언트(JSON)',
    jsonNoun: 'JSON 설정',
    copyLabel: (noun: string) => `${noun} 복사`,
    done: '완료',
    cancel: '취소',
    close: '닫기',
    issuedBy: '발급자',
    issuedAt: '발급 시각',
    delete: '삭제',
    deleteTitle: '이 키를 삭제하시겠습니까?',
    deleted: '삭제되었습니다',
    invalid: '입력값이 올바르지 않습니다. 이름은 64자 이하, 허용 IP는 1–20개의 주소 또는 CIDR(IPv4 /16, IPv6 /48 이상), 유효 기간은 1–24시간이어야 합니다.',
    tooMany: '만료되지 않은 키는 최대 20개까지 발급할 수 있습니다. 기존 키를 먼저 삭제하십시오.',
    mcpUnavailable: 'MCP가 환경 변수로 비활성화되어 있습니다.',
    mcpDisabled: 'MCP를 먼저 활성화하십시오.',
    sessionRequired: '관리자 계정으로 로그인한 후 키를 발급하십시오.',
    failed: (code: string) => `발급 중 오류가 발생했습니다: ${code}`,
    saveFailed: (code: string) => `저장 중 오류가 발생했습니다: ${code}`,
    deleteFailed: (code: string) => `삭제 중 오류가 발생했습니다: ${code}`,
    loadFailed: (code: string) => `MCP 설정을 불러오는 중 오류가 발생했습니다: ${code}`,
  });

  const validityHours = ['1', '4', '8', '24'];
  const accesses: McpAccess[] = ['read', 'write'];

  let view = $state<McpView | null>(null);
  let enabled = $state(false);
  let loadError = $state('');
  let saveError = $state('');
  let saving = $state(false);
  const dirty = $derived(Boolean(view) && enabled !== view?.enabled);
  // 도메인을 등록하기 전에는 관리 주소가 없으므로, 지금 콘솔을 연 주소(SSH로 연결한 로컬 관리 포트)의 /mcp를 안내합니다.
  const endpoint = $derived(view?.endpoint ?? `${location.origin}/mcp`);
  const canIssue = $derived(Boolean(view?.available && view.enabled));

  const formatTime = (value: string): string => {
    const time = Date.parse(value);
    return Number.isNaN(time) ? value : new Intl.DateTimeFormat(intlLocale(), { dateStyle: 'medium', timeStyle: 'short' }).format(time);
  };

  const adopt = (next: McpView): void => { view = next; enabled = next.enabled; };

  onMount(() => {
    api<McpView>('/api/v1/mcp').then(adopt).catch((cause) => { loadError = t().loadFailed(errorMessage(cause)); });
  });

  async function saveEnabled(): Promise<void> {
    if (!view || saving) return;
    saving = true;
    saveError = '';
    try {
      adopt(await api<McpView>('/api/v1/mcp', { method: 'PUT', body: JSON.stringify({ enabled }) }));
      toast.success(t().saved);
    } catch (cause) {
      const code = errorMessage(cause);
      saveError = code === 'mcp_unavailable' ? t().mcpUnavailable : t().saveFailed(code);
    } finally {
      saving = false;
    }
  }

  function revertEnabled(): void {
    if (view) enabled = view.enabled;
    saveError = '';
  }

  // 발급 대화상자: 발급하면 같은 대화상자가 값 화면으로 바뀝니다. issued가 비어 있으면 입력 화면입니다.
  let issueOpen = $state(false);
  let busy = $state(false);
  let form = $state<{ name: string; access: McpAccess; ranges: string[]; hours: string }>({ name: '', access: 'read', ranges: [], hours: '8' });
  let formError = $state('');
  let rangeMissing = $state(false);
  let issued = $state('');
  const currentAdded = $derived(Boolean(view?.client_range && form.ranges.some((value) => value.toLowerCase() === view?.client_range?.toLowerCase())));
  const claudeCommand = $derived(`claude mcp add --transport http meerkat ${endpoint} --header "Authorization: Bearer ${issued}"`);
  const jsonConfig = $derived(JSON.stringify({ mcpServers: { meerkat: { type: 'http', url: endpoint, headers: { Authorization: `Bearer ${issued}` } } } }, null, 2));

  function openIssue(): void {
    form = { name: '', access: 'read', ranges: view?.client_range ? [view.client_range] : [], hours: '8' };
    formError = '';
    rangeMissing = false;
    issued = '';
    issueOpen = true;
  }

  // 값은 대화상자가 완전히 닫힌 뒤에 지워, 닫히는 동안 입력 화면으로 바뀌어 보이지 않게 합니다.
  function issueClosed(open: boolean): void {
    if (!open) issued = '';
  }

  function addCurrent(): void {
    if (view?.client_range && !currentAdded) {
      form.ranges = [...form.ranges, view.client_range];
      rangeMissing = false;
    }
  }

  async function submit(event: SubmitEvent): Promise<void> {
    event.preventDefault();
    if (!view || busy) return;
    if (!form.ranges.length) {
      rangeMissing = true;
      document.getElementById('mcp-key-ranges')?.focus();
      return;
    }
    busy = true;
    formError = '';
    try {
      const body: McpKeyInput = { name: form.name.trim(), access: form.access, ranges: [...form.ranges], hours: Number(form.hours) };
      const result = await api<CreatedMcpKey>('/api/v1/mcp/keys', { method: 'POST', body: JSON.stringify(body) });
      view.keys = [result.key, ...view.keys];
      issued = result.value;
      // 입력 화면의 버튼이 사라지므로, 다음에 할 일인 복사 버튼으로 초점을 옮깁니다.
      await tick();
      document.querySelector<HTMLElement>('#mcp-key-value button')?.focus();
    } catch (cause) {
      const code = errorMessage(cause);
      formError = code === 'invalid_mcp_key' ? t().invalid
        : code === 'too_many_mcp_keys' ? t().tooMany
        : code === 'mcp_unavailable' ? t().mcpUnavailable
        : code === 'mcp_disabled' ? t().mcpDisabled
        : code === 'admin_session_required' ? t().sessionRequired
        : t().failed(code);
    } finally {
      busy = false;
    }
  }

  // 상세 대화상자: 열 때의 키를 복사해 두어, 삭제 뒤 닫히는 동안에도 내용이 남게 합니다.
  let detailOpen = $state(false);
  let selected = $state<McpKey | null>(null);
  let confirmOpen = $state(false);
  let detailError = $state('');

  function openDetail(key: McpKey): void {
    selected = { ...key, ranges: [...key.ranges] };
    detailError = '';
    detailOpen = true;
  }

  async function remove(): Promise<void> {
    if (!view || !selected || busy) return;
    const id = selected.id;
    busy = true;
    detailError = '';
    try {
      try {
        await api(`/api/v1/mcp/keys/${encodeURIComponent(id)}`, { method: 'DELETE' });
      } catch (cause) {
        // 이미 지워진 키는 목록에서만 빼면 됩니다.
        if (errorMessage(cause) !== 'mcp_key_not_found') throw cause;
      }
      view.keys = view.keys.filter((key) => key.id !== id);
      confirmOpen = false;
      detailOpen = false;
      toast.success(t().deleted);
    } catch (cause) {
      confirmOpen = false;
      detailError = t().deleteFailed(errorMessage(cause));
    } finally {
      busy = false;
    }
  }
</script>

<div class="grid min-w-0 gap-4">
  <Card.Root size="sm" role="region" aria-labelledby="mcp-title">
    <Card.Header>
      <Card.Title id="mcp-title" class="flex items-center gap-1">{t().title}<InfoTooltip id="mcp-tip" label={t().title} description={t().tip} /></Card.Title>
    </Card.Header>
    <Card.Content class="grid gap-4">
      {#if loadError}
        <Alert.Root variant="destructive"><Warning aria-hidden="true" /><Alert.Description class="break-keep">{loadError}</Alert.Description></Alert.Root>
      {:else if !view}
        <Skeleton class="h-24 w-full" />
      {:else}
        {#if !view.available}<Alert.Root><Warning aria-hidden="true" /><Alert.Description class="break-keep">{t().unavailable}</Alert.Description></Alert.Root>{/if}
        {#if saveError}<Alert.Root variant="destructive"><Warning aria-hidden="true" /><Alert.Description class="break-keep">{saveError}</Alert.Description></Alert.Root>{/if}
        <Field.Group class="gap-0">
          <Field.Field orientation="horizontal">
            <Field.Content>
              <Field.Label for="mcp-enabled">{t().enable}</Field.Label>
              <Field.Description>{t().toolCount(view.tools.read, view.tools.write)}</Field.Description>
            </Field.Content>
            <!-- 환경 변수로 꺼져 있으면 저장값과 상관없이 꺼진 상태로 보여 줍니다. -->
            <Switch id="mcp-enabled" bind:checked={() => view!.available && enabled, (value) => (enabled = value)} disabled={saving || !view.available} />
          </Field.Field>
          {#if view.available}
            <Field.Separator class="my-3" />
            <Field.Field>
              <div class="flex items-center gap-1"><Field.Label id="mcp-endpoint-label">{t().endpoint}</Field.Label><InfoTooltip id="mcp-endpoint-tip" label={t().endpoint} description={t().endpointTip} /></div>
              <div role="group" aria-labelledby="mcp-endpoint-label" class="border bg-muted px-3 py-2 text-xs"><CopyText value={endpoint} class="font-mono" /></div>
            </Field.Field>
          {/if}
        </Field.Group>
      {/if}
    </Card.Content>
    {#if dirty || saving}
      <Card.Footer class="justify-end gap-2">
        <Button variant="outline" disabled={saving} onclick={revertEnabled}><ArrowUndo aria-hidden="true" />{t().revert}</Button>
        <Button disabled={saving} onclick={saveEnabled}>{#if saving}<Spinner aria-hidden="true" />{t().saving}{:else}<Save aria-hidden="true" />{t().save}{/if}</Button>
      </Card.Footer>
    {/if}
  </Card.Root>

  {#if view}
    <Card.Root size="sm" role="region" aria-labelledby="mcp-keys-title">
      <Card.Header>
        <Card.Title id="mcp-keys-title" class="flex items-center gap-1">{t().keys}<InfoTooltip id="mcp-keys-tip" label={t().keys} description={t().keysTip} /></Card.Title>
        {#if !canIssue}<Card.Description>{view.available ? t().needsEnable : t().needsEnvironment}</Card.Description>{/if}
        <Card.Action>
          <Button variant="outline" size="sm" disabled={!canIssue} onclick={openIssue}><Add12 aria-hidden="true" />{t().issue}</Button>
        </Card.Action>
      </Card.Header>
      <Card.Content>
        {#if view.keys.length}
          <div class="overflow-x-auto border">
            <Table.Root>
              <Table.Header class="bg-muted">
                <Table.Row class="hover:bg-transparent">
                  <Table.Head class="pl-4">{t().name}</Table.Head>
                  <Table.Head>{t().access}</Table.Head>
                  <Table.Head class="hidden sm:table-cell">{t().allowedIps}</Table.Head>
                  <Table.Head class="hidden lg:table-cell">{t().lastUsed}</Table.Head>
                  <Table.Head class="pr-4">{t().expires}</Table.Head>
                </Table.Row>
              </Table.Header>
              <Table.Body>
                {#each view.keys as key (key.id)}
                  <Table.Row class="relative cursor-pointer">
                    <Table.Cell class="pl-4">
                      <button type="button" class="block max-w-40 truncate text-left text-sm font-medium outline-none after:absolute after:inset-0 text-link focus-visible:ring-3 focus-visible:ring-ring/50 sm:max-w-56" onclick={() => openDetail(key)}>{key.name}</button>
                    </Table.Cell>
                    <Table.Cell><Badge variant={key.access === 'write' ? 'secondary' : 'outline'} class="select-none">{t().accessLabels[key.access]}</Badge></Table.Cell>
                    <Table.Cell class="hidden sm:table-cell">
                      <span class="flex items-center gap-1.5">
                        <span class="max-w-44 truncate font-mono">{key.ranges[0]}</span>
                        {#if key.ranges.length > 1}<span class="text-muted-foreground tabular-nums">+{(key.ranges.length - 1).toLocaleString(intlLocale())}</span>{/if}
                      </span>
                    </Table.Cell>
                    <Table.Cell class="hidden tabular-nums lg:table-cell">
                      {#if key.last_used_at}{formatTime(key.last_used_at)}{:else}<span class="text-muted-foreground">{t().neverUsed}</span>{/if}
                    </Table.Cell>
                    <Table.Cell class="pr-4">
                      <span class="flex items-center gap-1.5">
                        <span class="tabular-nums" class:text-muted-foreground={key.expired}>{formatTime(key.expires_at)}</span>
                        {#if key.expired}<Badge variant="outline" class="text-muted-foreground select-none">{t().expired}</Badge>{/if}
                      </span>
                    </Table.Cell>
                  </Table.Row>
                {/each}
              </Table.Body>
            </Table.Root>
          </div>
        {:else}
          <Empty.Root class="border border-dashed">
            <Empty.Header>
              <Empty.Media variant="icon"><Bot20 class="size-5" aria-hidden="true" /></Empty.Media>
              <Empty.Title>{t().noKeys}</Empty.Title>
            </Empty.Header>
          </Empty.Root>
        {/if}
      </Card.Content>
    </Card.Root>
  {/if}
</div>

<Dialog.Root bind:open={() => issueOpen, (open) => { if (!busy) issueOpen = open; }} onOpenChangeComplete={issueClosed}>
  <!-- 값 화면에서는 바깥을 눌러 실수로 닫아 값을 잃지 않도록, 완료·Esc로만 닫습니다. -->
  <Dialog.Content class="max-h-[calc(100dvh-2rem)] overflow-y-auto sm:max-w-xl" onInteractOutside={(event) => { if (issued) event.preventDefault(); }}>
    {#if issued}
      <div class="grid min-w-0 gap-4">
        <Dialog.Header>
          <Dialog.Title>{t().issuedTitle}</Dialog.Title>
        </Dialog.Header>
        <Alert.Root><Warning aria-hidden="true" /><Alert.Description class="break-keep">{t().shownOnce}</Alert.Description></Alert.Root>
        <Field.Set>
          <Field.Legend variant="label">{t().keyValue}</Field.Legend>
          <div id="mcp-key-value">{@render codeBlock(issued, t().keyValue)}</div>
        </Field.Set>
        <Field.Set>
          <Field.Legend variant="label">{t().claudeCode}</Field.Legend>
          {@render codeBlock(claudeCommand, t().claudeCodeNoun)}
        </Field.Set>
        <Field.Set>
          <Field.Legend variant="label">{t().jsonConfig}</Field.Legend>
          {@render codeBlock(jsonConfig, t().jsonNoun)}
        </Field.Set>
        <Dialog.Footer>
          <Button onclick={() => (issueOpen = false)}>{t().done}</Button>
        </Dialog.Footer>
      </div>
    {:else}
      <form class="grid gap-4" onsubmit={submit}>
        <Dialog.Header>
          <Dialog.Title>{t().issueTitle}</Dialog.Title>
        </Dialog.Header>
        <Field.Group>
          <Field.Field>
            <Field.Label for="mcp-key-name">{t().keyName}</Field.Label>
            <Input id="mcp-key-name" bind:value={form.name} maxlength={64} pattern=".*\S.*" autocomplete="off" placeholder={t().keyNamePlaceholder} required />
          </Field.Field>
          <Field.Set>
            <Field.Legend>{t().scope}</Field.Legend>
            <Item.Group>
              <Item.Root variant="outline" size="sm" class="flex-col items-stretch bg-muted/50">
                <Field.Set>
                  <Field.Legend variant="label">{t().access}</Field.Legend>
                  <RadioGroup.Root value={form.access} onValueChange={(value) => { form.access = value === 'write' ? 'write' : 'read'; }} orientation="horizontal" class="flex flex-wrap gap-x-6 gap-y-2">
                    {#each accesses as access (access)}
                      <Field.Field orientation="horizontal" class="w-auto">
                        <RadioGroup.Item value={access} id={`mcp-key-access-${access}`} />
                        <Field.Label for={`mcp-key-access-${access}`} class="font-normal">{t().accessLabels[access]}</Field.Label>
                      </Field.Field>
                    {/each}
                  </RadioGroup.Root>
                  {#if view}<Field.Description>{t().accessHints[form.access](form.access === 'write' ? view.tools.write : view.tools.read)}</Field.Description>{/if}
                </Field.Set>
              </Item.Root>
              <Item.Root variant="outline" size="sm" class="flex-col items-stretch bg-muted/50">
                <Field.Field>
                  <div class="flex items-center justify-between gap-2">
                    <Field.Label for="mcp-key-ranges">{t().allowedIps}</Field.Label>
                    {#if view?.client_range}
                      <Button variant="outline" size="sm" disabled={busy || currentAdded} onclick={addCurrent}><Add12 aria-hidden="true" />{t().addCurrent}</Button>
                    {/if}
                  </div>
                  <TagInput id="mcp-key-ranges" ariaLabel={t().allowedIps} bind:values={() => form.ranges, (next) => { form.ranges = next; if (next.length) rangeMissing = false; }} lowercase mono placeholder="203.0.113.24, 2001:db8::/64" />
                  {#if rangeMissing && !form.ranges.length}
                    <Field.Error>{t().needsRange}</Field.Error>
                  {:else}
                    <Field.Description>{t().ipHint}</Field.Description>
                  {/if}
                  {#if view?.client_shared && currentAdded}<Alert.Root><Warning aria-hidden="true" /><Alert.Description class="break-keep">{t().shared}</Alert.Description></Alert.Root>{/if}
                </Field.Field>
              </Item.Root>
              <Item.Root variant="outline" size="sm" class="flex-col items-stretch bg-muted/50">
                <Field.Set>
                  <Field.Legend variant="label">{t().validity}</Field.Legend>
                  <RadioGroup.Root bind:value={form.hours} orientation="horizontal" class="flex flex-wrap gap-x-6 gap-y-2">
                    {#each validityHours as hours (hours)}
                      <Field.Field orientation="horizontal" class="w-auto">
                        <RadioGroup.Item value={hours} id={`mcp-key-hours-${hours}`} />
                        <Field.Label for={`mcp-key-hours-${hours}`} class="font-normal">{t().hours(Number(hours))}</Field.Label>
                      </Field.Field>
                    {/each}
                  </RadioGroup.Root>
                </Field.Set>
              </Item.Root>
            </Item.Group>
          </Field.Set>
        </Field.Group>
        {#if formError}<Alert.Root variant="destructive"><Warning aria-hidden="true" /><Alert.Description class="break-keep">{formError}</Alert.Description></Alert.Root>{/if}
        <Dialog.Footer>
          <Button variant="outline" disabled={busy} onclick={() => (issueOpen = false)}>{t().cancel}</Button>
          <Button type="submit" disabled={busy}>{#if busy}<Spinner aria-hidden="true" />{t().issuing}{:else}{t().issue}{/if}</Button>
        </Dialog.Footer>
      </form>
    {/if}
  </Dialog.Content>
</Dialog.Root>

<Dialog.Root bind:open={() => detailOpen, (open) => { if (!busy) detailOpen = open; }}>
  <Dialog.Content class="max-h-[calc(100dvh-2rem)] overflow-y-auto sm:max-w-lg">
    {#if selected}
      <div class="grid min-w-0 gap-4">
        <Dialog.Header>
          <Dialog.Title class="wrap-anywhere">{selected.name}</Dialog.Title>
        </Dialog.Header>
        <dl class="grid grid-cols-[auto_minmax(0,1fr)] gap-x-6 gap-y-2 text-sm">
          <dt class="text-muted-foreground">{t().access}</dt>
          <dd class="min-w-0"><Badge variant={selected.access === 'write' ? 'secondary' : 'outline'} class="select-none">{t().accessLabels[selected.access]}</Badge></dd>
          <dt class="text-muted-foreground">{t().allowedIps}</dt>
          <dd class="flex min-w-0 flex-wrap gap-1.5">
            {#each selected.ranges as range (range)}<Badge variant="outline" class="font-mono">{range}</Badge>{/each}
          </dd>
          <dt class="text-muted-foreground">{t().issuedBy}</dt>
          <dd class="min-w-0 truncate">{selected.created_by}</dd>
          <dt class="text-muted-foreground">{t().issuedAt}</dt>
          <dd class="min-w-0 tabular-nums">{formatTime(selected.created_at)}</dd>
          <dt class="text-muted-foreground">{t().expires}</dt>
          <dd class="flex min-w-0 flex-wrap items-center gap-1.5">
            <span class="tabular-nums">{formatTime(selected.expires_at)}</span>
            {#if selected.expired}<Badge variant="outline" class="text-muted-foreground select-none">{t().expired}</Badge>{/if}
          </dd>
          <dt class="text-muted-foreground">{t().lastUsed}</dt>
          <dd class="min-w-0 tabular-nums">{#if selected.last_used_at}{formatTime(selected.last_used_at)}{:else}<span class="text-muted-foreground">{t().neverUsed}</span>{/if}</dd>
        </dl>
        <Separator />
        {#if detailError}<Alert.Root variant="destructive"><Warning aria-hidden="true" /><Alert.Description class="break-keep">{detailError}</Alert.Description></Alert.Root>{/if}
        <Dialog.Footer>
          <Button variant="destructive" disabled={busy} onclick={() => (confirmOpen = true)}>{t().delete}</Button>
          <Button variant="outline" class="sm:ml-auto" disabled={busy} onclick={() => (detailOpen = false)}>{t().close}</Button>
        </Dialog.Footer>
      </div>
    {/if}
  </Dialog.Content>
</Dialog.Root>

<AlertDialog.Root bind:open={() => confirmOpen, (open) => { if (!busy) confirmOpen = open; }}>
  <AlertDialog.Content>
    <AlertDialog.Header>
      <AlertDialog.Title>{t().deleteTitle}</AlertDialog.Title>
      <AlertDialog.Description class="wrap-anywhere">{selected?.name}</AlertDialog.Description>
    </AlertDialog.Header>
    <AlertDialog.Footer>
      <AlertDialog.Cancel disabled={busy}>{t().cancel}</AlertDialog.Cancel>
      <Button variant="destructive" disabled={busy} onclick={remove}>{#if busy}<Spinner aria-hidden="true" />{/if}{t().delete}</Button>
    </AlertDialog.Footer>
  </AlertDialog.Content>
</AlertDialog.Root>

{#snippet codeBlock(value: string, noun: string)}
  <div class="relative min-w-0">
    <pre class="border bg-muted/50 py-3 pr-12 pl-3 font-mono text-xs break-all whitespace-pre-wrap"><code>{value}</code></pre>
    <div class="absolute top-1.5 right-1.5"><IconButton label={t().copyLabel(noun)} icon={Copy} side="left" onclick={() => copyToClipboard(value)} /></div>
  </div>
{/snippet}
