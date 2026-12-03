<script lang="ts">
  import { tick } from 'svelte';
  import * as Alert from '$lib/components/ui/alert/index.js';
  import * as AlertDialog from '$lib/components/ui/alert-dialog/index.js';
  import { Button } from '$lib/components/ui/button/index.js';
  import { Checkbox } from '$lib/components/ui/checkbox/index.js';
  import * as Dialog from '$lib/components/ui/dialog/index.js';
  import * as Field from '$lib/components/ui/field/index.js';
  import { Input } from '$lib/components/ui/input/index.js';
  import { Spinner } from '$lib/components/ui/spinner/index.js';
  import * as ToggleGroup from '$lib/components/ui/toggle-group/index.js';
  import { toast } from 'svelte-sonner';
  import { api, connectorLabel, errorMessage } from '../api';
  import { intlLocale, translations } from '../i18n.svelte';
  import { Add, Edit, Folder, Warning } from '../icons';
  import type { Connector, ConnectorCategory } from '../types';
  import IconButton from './IconButton.svelte';

  // 터널 목록 위의 카테고리 줄. 한 단계짜리 카테고리(폴더)를 segmented 컨트롤(ToggleGroup)로 고르고(전체 · 카테고리 · 미분류),
  // 옆의 버튼으로 카테고리를 추가하거나 고른 카테고리를 편집합니다. 추가·편집 대화상자에서 이름과 함께 그 카테고리에 넣을 터널을
  // 체크해 한 번에 옮기고, 편집에서는 카테고리를 삭제할 수 있습니다(터널은 미분류가 됩니다).
  // value는 고른 카테고리('' 전체, 'none' 미분류, 그 밖에는 카테고리 id)이고 주소 query(?category=)가 단일 출처라 onSelect로 바꿉니다.
  // 저장하면 onChanged로 목록을 다시 불러옵니다.
  let { categories, connectors, value, onSelect, onChanged }: {
    categories: ConnectorCategory[];
    connectors: Connector[];
    value: string;
    onSelect: (next: string) => void;
    onChanged: () => Promise<void>;
  } = $props();

  const t = translations({
    aria: 'Categories',
    all: 'All',
    uncategorized: 'Uncategorized',
    add: 'Add category',
    edit: 'Edit category',
    name: 'Name',
    tunnels: 'Tunnels',
    tunnelsHint: 'Checked tunnels move into this category.',
    search: 'Search tunnels',
    noMatches: 'No matching tunnels',
    inOther: (name: string) => `In ${name}`,
    delete: 'Delete',
    deleteTitle: 'Delete this category?',
    deleteWarning: (name: string) => `${name} is deleted. Its tunnels stay and become uncategorized.`,
    cancel: 'Cancel',
    save: 'Save',
    saving: 'Saving…',
    saved: 'Saved',
    deleted: 'Deleted',
    invalidName: 'Enter a name of up to 32 characters.',
    nameTaken: 'A category with this name already exists.',
    tooMany: 'You can create up to 50 categories.',
    categoryGone: 'This category was deleted elsewhere.',
    tunnelGone: 'A tunnel was deleted elsewhere. The list has been reloaded; save again.',
    failed: (code: string) => `Couldn't save: ${code}`,
  }, {
    aria: '카테고리',
    all: '전체',
    uncategorized: '미분류',
    add: '카테고리 추가',
    edit: '카테고리 편집',
    name: '이름',
    tunnels: '터널',
    tunnelsHint: '선택한 터널을 이 카테고리로 이동합니다.',
    search: '터널 검색',
    noMatches: '일치하는 터널이 없습니다',
    inOther: (name: string) => `현재 ${name}`,
    delete: '삭제',
    deleteTitle: '카테고리를 삭제하시겠습니까?',
    deleteWarning: (name: string) => `${name} 카테고리를 삭제합니다. 터널은 삭제되지 않고 미분류로 이동합니다.`,
    cancel: '취소',
    save: '저장',
    saving: '저장 중…',
    saved: '저장되었습니다',
    deleted: '삭제되었습니다',
    invalidName: '이름은 32자 이내로 입력하십시오.',
    nameTaken: '같은 이름의 카테고리가 이미 있습니다.',
    tooMany: '카테고리는 최대 50개까지 만들 수 있습니다.',
    categoryGone: '카테고리가 이미 삭제되었습니다.',
    tunnelGone: '삭제된 터널이 있습니다. 목록을 다시 불러왔으니 다시 저장하십시오.',
    failed: (code: string) => `저장 중 오류가 발생했습니다: ${code}`,
  });
  const maxCategories = 50;
  const describe = (code: string): string =>
    ({ invalid_category_name: t().invalidName, category_name_taken: t().nameTaken, too_many_categories: t().tooMany, category_not_found: t().categoryGone, connector_not_found: t().tunnelGone } as Record<string, string>)[code] ?? t().failed(code);

  // 카테고리는 이름순(화면 언어의 정렬)으로 보여 줍니다.
  const sorted = $derived([...categories].sort((a, b) => a.name.localeCompare(b.name, intlLocale())));
  const counts = $derived.by(() => {
    const out = new Map<string, number>();
    for (const connector of connectors) {
      const key = connector.category_id && categories.some((category) => category.id === connector.category_id) ? connector.category_id : 'none';
      out.set(key, (out.get(key) ?? 0) + 1);
    }
    return out;
  });
  const selected = $derived(categories.find((category) => category.id === value));
  const categoryName = (id: string | undefined): string => categories.find((category) => category.id === id)?.name ?? '';

  // 추가와 편집은 같은 대화상자입니다. editingId가 비어 있으면 추가입니다. 추가한 뒤 터널을 옮기다 실패하면 편집으로 바뀌어
  // 다시 저장해도 카테고리를 또 만들지 않습니다.
  let open = $state(false);
  let editingId = $state('');
  // 이 대화상자에서 만든 카테고리인지. 터널을 옮기다 실패해 다시 저장해도 성공하면 그 카테고리를 고릅니다.
  let createdHere = false;
  let savedName = $state('');
  let name = $state('');
  let members = $state<string[]>([]);
  // 열 때 이미 이 카테고리에 있던 터널. 목록 맨 위에 두고, 체크를 바꿔도 순서는 그대로 둡니다.
  let initial = $state<string[]>([]);
  // 저장으로 옮긴 결과까지 반영한 소속. 목록은 10초마다 새로 오므로, 그 사이 다른 곳에서 바뀐 터널을 사용자가 건드리지
  // 않았는데 되돌리지 않도록 살아 있는 목록이 아니라 이것과 비교합니다.
  let baseline: string[] = [];
  let query = $state('');
  let error = $state('');
  let busy = $state(false);
  let confirmOpen = $state(false);
  const ordered = $derived([...connectors].sort((a, b) => Number(initial.includes(b.id)) - Number(initial.includes(a.id)) || connectorLabel(a).localeCompare(connectorLabel(b), intlLocale())));
  const shown = $derived.by(() => {
    const terms = query.trim().toLocaleLowerCase().split(/\s+/).filter(Boolean);
    return ordered.filter((connector) => terms.every((term) => `${connectorLabel(connector)} ${connector.name}`.toLocaleLowerCase().includes(term)));
  });

  async function openDialog(category?: ConnectorCategory): Promise<void> {
    editingId = category?.id ?? '';
    createdHere = false;
    savedName = category?.name ?? '';
    name = category?.name ?? '';
    members = category ? connectors.filter((connector) => connector.category_id === category.id).map((connector) => connector.id) : [];
    initial = [...members];
    baseline = [...members];
    query = '';
    error = '';
    open = true;
    await tick();
    document.getElementById('tunnel-category-name')?.focus();
  }

  async function save(event: SubmitEvent): Promise<void> {
    event.preventDefault();
    if (busy) return;
    // 서버처럼 NFC로 합친 뒤 글자 수를 확인합니다. 입력창의 maxlength는 UTF-16 단위라 분해형 한글이나 이모지를 32자 전에 자르므로 쓰지 않습니다.
    // 이전 릴리스가 저장한 이름은 NFC가 아닐 수 있으므로, 표기만 다른 자기 이름은 바꾸지 않은 것으로 보고 이름 변경도 길이 확인도 건너뜁니다.
    const clean = name.normalize('NFC').trim();
    const unchanged = !!editingId && clean === savedName.normalize('NFC').trim();
    if (!unchanged && [...clean].length > 32) {
      error = t().invalidName;
      return;
    }
    busy = true;
    error = '';
    try {
      if (!editingId) {
        const created = await api<ConnectorCategory>('/api/v1/connector-categories', { method: 'POST', body: JSON.stringify({ name: clean }) });
        editingId = created.id;
        createdHere = true;
        savedName = created.name;
      } else if (!unchanged) {
        const renamed = await api<ConnectorCategory>(`/api/v1/connector-categories/${encodeURIComponent(editingId)}`, { method: 'PATCH', body: JSON.stringify({ name: clean }) });
        savedName = renamed.name;
      }
      // 체크를 바꾼 터널만 옮깁니다. 체크를 푼 터널은 아직 이 카테고리에 있을 때만 미분류로 돌립니다.
      // 하나씩 옮기므로 중간에 실패하면 옮긴 것까지 baseline에 남아, 다시 저장할 때 나머지만 보냅니다.
      const id = editingId;
      for (const connector of connectors.filter((entry) => members.includes(entry.id) !== baseline.includes(entry.id))) {
        const join = members.includes(connector.id);
        if (join || connector.category_id === id) {
          await api(`/api/v1/connectors/${encodeURIComponent(connector.id)}`, { method: 'PATCH', body: JSON.stringify({ category_id: join ? id : '' }) });
        }
        baseline = join ? [...baseline, connector.id] : baseline.filter((entry) => entry !== connector.id);
      }
      await onChanged();
      open = false;
      if (createdHere) onSelect(id);
      toast.success(t().saved);
    } catch (cause) {
      error = describe(errorMessage(cause));
      await onChanged().catch(() => {});
    } finally {
      busy = false;
    }
  }

  async function remove(): Promise<void> {
    if (!editingId || busy) return;
    busy = true;
    error = '';
    // 목록을 다시 불러오면 지운 카테고리가 사라져 value가 비므로, 고르고 있었는지는 먼저 봐 둡니다.
    const wasSelected = value === editingId;
    try {
      await api(`/api/v1/connector-categories/${encodeURIComponent(editingId)}`, { method: 'DELETE' });
      await onChanged();
      confirmOpen = false;
      open = false;
      if (wasSelected) onSelect('');
      toast.success(t().deleted);
    } catch (cause) {
      confirmOpen = false;
      error = describe(errorMessage(cause));
    } finally {
      busy = false;
    }
  }
</script>

<div class="flex min-w-0 items-center gap-2">
  <!-- 카테고리가 많으면 줄을 넘기지 않고 가로로 스크롤합니다. -->
  <div class="min-w-0 overflow-x-auto">
    <ToggleGroup.Root type="single" variant="outline" class="w-max" aria-label={t().aria} bind:value={() => value || 'all', (next) => { if (next) onSelect(next === 'all' ? '' : next); }}>
      {@render segment('all', t().all, connectors.length, false)}
      {#each sorted as category (category.id)}
        {@render segment(category.id, category.name, counts.get(category.id) ?? 0, true)}
      {/each}
      {#if categories.length}{@render segment('none', t().uncategorized, counts.get('none') ?? 0, false)}{/if}
    </ToggleGroup.Root>
  </div>
  {#if selected}<IconButton label={t().edit} icon={Edit} variant="outline" size="icon" onclick={() => openDialog(selected)} />{/if}
  <IconButton label={t().add} icon={Add} variant="outline" size="icon" disabled={categories.length >= maxCategories} onclick={() => openDialog()} />
</div>

{#snippet segment(key: string, label: string, count: number, folder: boolean)}
  <!-- 같게 읽히는 이름을 Outlet이 "이름 (2)"로 나누므로, 긴 이름을 줄여도 번호는 보이게 따로 둡니다. -->
  {@const [, base = label, number = ''] = /^(.*\S)(\s\(\d+\))$/.exec(label) ?? []}
  <ToggleGroup.Item value={key} class="gap-1.5 px-3">
    {#if folder}<Folder class="text-muted-foreground" aria-hidden="true" />{/if}
    <span class="flex min-w-0"><span class="max-w-40 truncate">{base}</span>{#if number}<span class="shrink-0 whitespace-pre">{number}</span>{/if}</span>
    <span class="text-muted-foreground tabular-nums">{count.toLocaleString(intlLocale())}</span>
  </ToggleGroup.Item>
{/snippet}

<Dialog.Root bind:open={() => open, (next) => { if (!busy) open = next; }}>
  <Dialog.Content class="max-h-[calc(100dvh-2rem)] overflow-y-auto sm:max-w-md">
    <form class="grid gap-4" onsubmit={save}>
      <Dialog.Header>
        <Dialog.Title>{editingId ? t().edit : t().add}</Dialog.Title>
      </Dialog.Header>
      <Field.Group>
        <Field.Field>
          <Field.Label for="tunnel-category-name">{t().name}</Field.Label>
          <Input id="tunnel-category-name" bind:value={name} pattern=".*\S.*" autocomplete="off" required />
        </Field.Field>
        <Field.Set>
          <Field.Legend variant="label">{t().tunnels}</Field.Legend>
          <Field.Description>{t().tunnelsHint}</Field.Description>
          {#if connectors.length > 8}
            <Input type="search" bind:value={query} onkeydown={(event) => { if (event.key === 'Enter') event.preventDefault(); }} placeholder={t().search} aria-label={t().search} autocomplete="off" />
          {/if}
          <div class="grid max-h-72 overflow-y-auto border" role="group" aria-label={t().tunnels}>
            {#each shown as connector (connector.id)}
              {@const other = connector.category_id && connector.category_id !== editingId ? categoryName(connector.category_id) : ''}
              <Field.Field orientation="horizontal" class="border-b px-3 py-2 last:border-b-0">
                <Checkbox
                  id={`tunnel-category-member-${connector.id}`}
                  checked={members.includes(connector.id)}
                  onCheckedChange={(checked) => { members = checked ? [...members, connector.id] : members.filter((id) => id !== connector.id); }}
                />
                <Field.Label for={`tunnel-category-member-${connector.id}`} class="min-w-0 flex-1 font-normal">
                  <span class="truncate">{connectorLabel(connector)}</span>
                  {#if other}<span class="ml-auto shrink-0 text-muted-foreground">{t().inOther(other)}</span>{/if}
                </Field.Label>
              </Field.Field>
            {:else}
              <p class="px-3 py-2 text-muted-foreground">{t().noMatches}</p>
            {/each}
          </div>
        </Field.Set>
      </Field.Group>
      {#if error}<Alert.Root variant="destructive"><Warning aria-hidden="true" /><Alert.Description>{error}</Alert.Description></Alert.Root>{/if}
      <Dialog.Footer>
        {#if editingId}
          <Button variant="destructive" class="sm:mr-auto" disabled={busy} onclick={() => { confirmOpen = true; }}>{t().delete}</Button>
        {/if}
        <Button variant="outline" disabled={busy} onclick={() => { open = false; }}>{t().cancel}</Button>
        <Button type="submit" disabled={busy}>{#if busy}<Spinner aria-hidden="true" />{t().saving}{:else}{t().save}{/if}</Button>
      </Dialog.Footer>
    </form>
  </Dialog.Content>
</Dialog.Root>

<AlertDialog.Root bind:open={() => confirmOpen, (next) => { if (!busy) confirmOpen = next; }}>
  <AlertDialog.Content>
    <AlertDialog.Header>
      <AlertDialog.Title>{t().deleteTitle}</AlertDialog.Title>
      <AlertDialog.Description>{t().deleteWarning(savedName)}</AlertDialog.Description>
    </AlertDialog.Header>
    <AlertDialog.Footer>
      <AlertDialog.Cancel disabled={busy}>{t().cancel}</AlertDialog.Cancel>
      <Button variant="destructive" disabled={busy} onclick={remove}>{#if busy}<Spinner aria-hidden="true" />{/if}{t().delete}</Button>
    </AlertDialog.Footer>
  </AlertDialog.Content>
</AlertDialog.Root>
