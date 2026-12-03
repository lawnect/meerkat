<script lang="ts">
  import { onMount } from 'svelte';
  import { Button } from '$lib/components/ui/button/index.js';
  import * as Empty from '$lib/components/ui/empty/index.js';
  import { api } from '../api';
  import { translations } from '../i18n.svelte';
  import { ArrowRight, Shield20 } from '../icons';
  import type { AccessProviderView, AccessToken, IpAddressesView, IpTagUse } from '../types';
  import AccessPolicySettings from './AccessPolicySettings.svelte';
  import AccessTokenSettings from './AccessTokenSettings.svelte';

  // 터널 상세의 접근 보호 탭. 접근 보호 화면의 접근 정책·접근 토큰 카드를 이 터널의 공개 주소(hostnames)로 걸러 보여 주고,
  // 그 자리에서 고치거나 추가할 수 있게 합니다(새 정책·토큰의 주소는 이 터널의 주소로 채워 둡니다).
  // 정책 카드가 쓰는 SSO 상태와 IP 주소록 태그는 여기서 한 번 불러옵니다. 토큰 목록은 토큰 카드가 전체를 채웁니다.
  // 주소가 없으면 경로 탭(서비스가 없으면 개요 탭)으로 보내는 안내만 보여 줍니다.
  let { hostnames, hasServices, onOpenTab }: { hostnames: string[]; hasServices: boolean; onOpenTab: (tab: 'overview' | 'routes') => void } = $props();

  const t = translations({
    noAddresses: 'No public addresses yet',
    noAddressesHint: 'Add a public address to protect it with access policies.',
    toRoutes: 'Add an address',
    toOverview: 'Add a service',
  }, {
    noAddresses: '공개 주소가 없습니다',
    noAddressesHint: '공개 주소를 추가하면 접근 정책을 적용할 수 있습니다.',
    toRoutes: '주소 추가',
    toOverview: '서비스 추가',
  });

  let providerEnabled = $state<boolean | null>(null);
  let tokens = $state<AccessToken[] | null>(null);
  let ipTags = $state<IpTagUse[] | null>(null);

  onMount(() => {
    api<AccessProviderView>('/api/v1/security/access-provider').then((view) => { providerEnabled = view.enabled; }).catch(() => {});
    api<IpAddressesView>('/api/v1/security/ip-addresses').then((view) => { ipTags = view.tags; }).catch(() => {});
  });
</script>

{#if hostnames.length}
  <AccessPolicySettings {providerEnabled} {tokens} {ipTags} scope={hostnames} />
  <AccessTokenSettings bind:tokens scope={hostnames} />
{:else}
  <Empty.Root class="border border-dashed bg-card">
    <Empty.Header>
      <Empty.Media variant="icon"><Shield20 class="size-5" aria-hidden="true" /></Empty.Media>
      <Empty.Title>{t().noAddresses}</Empty.Title>
      <Empty.Description>{t().noAddressesHint}</Empty.Description>
    </Empty.Header>
    <Empty.Content>
      <Button variant="outline" onclick={() => onOpenTab(hasServices ? 'routes' : 'overview')}>{hasServices ? t().toRoutes : t().toOverview}<ArrowRight aria-hidden="true" /></Button>
    </Empty.Content>
  </Empty.Root>
{/if}
