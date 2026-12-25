import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { createMemoryHistory, RouterProvider } from "@tanstack/react-router";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { buildRouter } from "../router";

/** Opens the app at a path, as a browser would. */
export function open(path: string) {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const router = buildRouter(queryClient, createMemoryHistory({ initialEntries: [path] }));
  render(
    <QueryClientProvider client={queryClient}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  );
  return { path: () => router.state.location.pathname, search: () => router.state.location.searchStr };
}

export const heading = (name: string) => screen.findByRole("heading", { name });
export const press = (name: string) => userEvent.click(screen.getByRole("button", { name }));
