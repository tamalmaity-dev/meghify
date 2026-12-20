import { useMutation, useQueryClient, type QueryKey } from "@tanstack/react-query";
import { toast } from "sonner";
import { errorMessage } from "@/shared/lib/errors";

export interface ApiMutationOptions<TVars, TData> {
  mutationFn: (vars: TVars) => Promise<TData>;
  /** Query keys to invalidate after the mutation succeeds. */
  invalidates?: QueryKey[];
  /** Success toast message or formatter. */
  success?: string | ((data: TData, vars: TVars) => string);
  /** Optional prefix for error toast messages. */
  error?: string;
  onSuccess?: (data: TData, vars: TVars) => void | Promise<void>;
  onError?: (err: unknown, vars: TVars) => void;
}

/**
 * Shared mutation wrapper that centralizes cache invalidation, error
 * extraction, and toast notifications instead of repeating boilerplate per screen.
 */
export function useApiMutation<TVars = void, TData = unknown>(
  opts: ApiMutationOptions<TVars, TData>,
) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: opts.mutationFn,
    onSuccess: async (data, vars) => {
      if (opts.invalidates?.length) {
        await Promise.all(
          opts.invalidates.map((queryKey) => queryClient.invalidateQueries({ queryKey })),
        );
      }
      if (opts.success) {
        toast.success(
          typeof opts.success === "function" ? opts.success(data, vars) : opts.success,
        );
      }
      await opts.onSuccess?.(data, vars);
    },
    onError: (err, vars) => {
      const msg = errorMessage(err);
      toast.error(opts.error ? `${opts.error}: ${msg}` : msg);
      opts.onError?.(err, vars);
    },
  });
}
