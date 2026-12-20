"use client";

import { useCallback, useEffect, useRef, useState } from "react";
import { ApiError, request, withParams } from "./client";

export interface Loaded<T> {
  /** The last answer. While a new one loads it still holds the previous one. */
  data?: T;
  error?: ApiError;
  loading: boolean;
  reload: () => void;
}

interface Settled<T> {
  path: string;
  data?: T;
  error?: ApiError;
}

function toApiError(cause: unknown): ApiError {
  if (cause instanceof ApiError) return cause;
  return new ApiError(0, "The gateway's answer can't be read.", ["Reload the page."]);
}

/** Loads a path, and again when it changes. Null waits. */
export function useApi<T>(path: string | null, refreshMillis?: number): Loaded<T> {
  const [settled, setSettled] = useState<Settled<T>>();
  const [round, setRound] = useState(0);
  const reload = useCallback(() => setRound((value) => value + 1), []);

  // biome-ignore lint/correctness/useExhaustiveDependencies: round starts the request again.
  useEffect(() => {
    if (path === null) return;
    const controller = new AbortController();
    request<T>(path, { signal: controller.signal }).then(
      (data) => {
        if (!controller.signal.aborted) setSettled({ path, data });
      },
      (cause) => {
        if (!controller.signal.aborted) setSettled({ path, error: toApiError(cause) });
      },
    );
    return () => controller.abort();
  }, [path, round]);

  useEffect(() => {
    if (!refreshMillis) return;
    const timer = setInterval(() => {
      if (document.visibilityState === "visible") reload();
    }, refreshMillis);
    return () => clearInterval(timer);
  }, [refreshMillis, reload]);

  return { data: settled?.data, error: settled?.error, loading: path !== null && settled?.path !== path, reload };
}

export interface Pages<T> extends Omit<Loaded<T[]>, "data"> {
  items?: T[];
  /** The first page as it came, for what a list says about all of its pages. */
  first?: unknown;
  /** Loads the next page. Missing at the end. */
  more?: () => void;
  loadingMore: boolean;
}

interface PagesState<T, Page> {
  path: string;
  pages: Page[];
  items: T[];
  error?: ApiError;
}

/** Loads a list page by page. `next` returns the parameters of the following page. */
export function usePages<Page extends { items: T[] }, T = Page["items"][number]>(
  path: string | null,
  next: (page: Page) => Record<string, string | number> | undefined,
): Pages<T> {
  const [state, setState] = useState<PagesState<T, Page>>();
  const [round, setRound] = useState(0);
  const [loadingMore, setLoadingMore] = useState(false);
  const controller = useRef<AbortController>(undefined);

  // biome-ignore lint/correctness/useExhaustiveDependencies: round starts the request again.
  useEffect(() => {
    if (path === null) return;
    const current = new AbortController();
    controller.current = current;
    setLoadingMore(false);
    request<Page>(path, { signal: current.signal }).then(
      (page) => {
        if (!current.signal.aborted) setState({ path, pages: [page], items: page.items });
      },
      (cause) => {
        if (!current.signal.aborted) setState({ path, pages: [], items: [], error: toApiError(cause) });
      },
    );
    return () => current.abort();
  }, [path, round]);

  const lastPage = state?.pages.at(-1);
  const following = lastPage && state?.path === path ? next(lastPage) : undefined;

  const more = () => {
    const signal = controller.current?.signal;
    if (!path || !following || loadingMore || !signal) return;
    setLoadingMore(true);
    const [base, search = ""] = path.split("?");
    request<Page>(withParams(base, { ...Object.fromEntries(new URLSearchParams(search)), ...following }), { signal })
      .then(
        (page) => {
          if (signal.aborted) return;
          setState(
            (old) =>
              old && { ...old, pages: [...old.pages, page], items: [...old.items, ...page.items], error: undefined },
          );
        },
        (cause) => {
          if (!signal.aborted) setState((old) => old && { ...old, error: toApiError(cause) });
        },
      )
      .finally(() => {
        if (!signal.aborted) setLoadingMore(false);
      });
  };

  const failed = state?.error !== undefined && state.pages.length === 0;
  return {
    items: state && !failed ? state.items : undefined,
    first: state && !failed ? state.pages[0] : undefined,
    error: state?.error,
    loading: path !== null && state?.path !== path,
    reload: useCallback(() => setRound((value) => value + 1), []),
    more: following && more,
    loadingMore,
  };
}
