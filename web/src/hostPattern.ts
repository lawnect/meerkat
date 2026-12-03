// 접근 정책·접근 토큰의 주소는 호스트 이름이나 '*.도메인'입니다. 와일드카드는 그 도메인 아래 모든 단계의 이름을 덮습니다(서버의 hostsMeet와 같음).
export const hostCovers = (pattern: string, host: string): boolean => pattern === host || (pattern.startsWith('*.') && host.endsWith(pattern.slice(1)));

// patterns 중 하나가 hosts 중 하나를 덮는지. 터널 상세의 접근 보호 탭이 그 터널 주소에 걸리는 정책·토큰만 고를 때 씁니다.
export const coversAny = (patterns: string[], hosts: string[]): boolean => patterns.some((pattern) => hosts.some((host) => hostCovers(pattern, host)));
