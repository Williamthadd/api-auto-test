import { useQuery } from '@tanstack/react-query';
import { fetchHealth } from '../../api/health';

export const healthQueryKey = ['health'] as const;

/** Polls the API health endpoint every 10 seconds. */
export function useHealth() {
  return useQuery({
    queryKey: healthQueryKey,
    queryFn: ({ signal }) => fetchHealth(signal),
    refetchInterval: 10_000,
  });
}
