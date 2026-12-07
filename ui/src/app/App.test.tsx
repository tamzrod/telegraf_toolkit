import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { BrowserRouter, MemoryRouter } from "react-router-dom";
import { afterEach, describe, expect, it, vi } from "vitest";
import { App } from "./App";
import { MODULES } from "./modules";
import type { Health } from "../types/health";

const health: Health = {
  status: "ok",
  service: "telegraf-toolkit-api",
  version: "0.0.0-scaffold",
  scaffold: true,
  connected: false,
  description: "scaffold",
};

function renderApp(initialPath = "/") {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  return render(
    <QueryClientProvider client={queryClient}>
      <MemoryRouter initialEntries={[initialPath]}>
        <App />
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

function mockHealthyBackend() {
  vi.spyOn(globalThis, "fetch").mockResolvedValue(
    new Response(JSON.stringify(health), {
      status: 200,
      headers: { "Content-Type": "application/json" },
    }),
  );
}

afterEach(() => {
  vi.restoreAllMocks();
});

describe("application shell", () => {
  it("renders the primary navigation with every registered module", () => {
    mockHealthyBackend();
    renderApp();

    const nav = screen.getByRole("navigation", { name: /primary/i });
    for (const module of MODULES) {
      expect(
        within(nav).getByRole("link", { name: module.label }),
      ).toBeInTheDocument();
    }
  });

  it("navigates directly to a module route without a click", () => {
    mockHealthyBackend();
    renderApp("/synchronizer");

    expect(
      screen.getByRole("heading", { level: 1, name: "Synchronizer" }),
    ).toBeInTheDocument();
    expect(screen.getByRole("status")).toHaveTextContent(/Not implemented/i);
  });

  it("navigates between modules through the sidebar links", async () => {
    mockHealthyBackend();
    const user = userEvent.setup();
    renderApp();

    const nav = screen.getByRole("navigation", { name: /primary/i });
    await user.click(within(nav).getByRole("link", { name: "Canonical Mapper" }));

    expect(
      screen.getByRole("heading", { level: 1, name: "Canonical Mapper" }),
    ).toBeInTheDocument();
    expect(
      within(nav).getByRole("link", { name: "Canonical Mapper" }),
    ).toHaveAttribute("aria-current", "page");
  });

  it("shows an explicit not-found page for unknown paths", () => {
    mockHealthyBackend();
    renderApp("/does-not-exist");

    expect(
      screen.getByRole("heading", { level: 1, name: /page not found/i }),
    ).toBeInTheDocument();
    expect(screen.queryByText(/Not implemented/i)).not.toBeInTheDocument();
  });

  it("supports back and forward navigation between modules", async () => {
    mockHealthyBackend();
    const user = userEvent.setup();
    window.history.pushState({}, "", "/");
    const queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    });
    render(
      <QueryClientProvider client={queryClient}>
        <BrowserRouter>
          <App />
        </BrowserRouter>
      </QueryClientProvider>,
    );

    const nav = screen.getByRole("navigation", { name: /primary/i });
    await user.click(within(nav).getByRole("link", { name: "Databases" }));
    expect(
      screen.getByRole("heading", { level: 1, name: "Databases" }),
    ).toBeInTheDocument();

    await user.click(within(nav).getByRole("link", { name: "Runtimes" }));
    expect(
      screen.getByRole("heading", { level: 1, name: "Runtimes" }),
    ).toBeInTheDocument();

    window.history.back();
    await waitFor(() =>
      expect(
        screen.getByRole("heading", { level: 1, name: "Databases" }),
      ).toBeInTheDocument(),
    );

    window.history.forward();
    await waitFor(() =>
      expect(
        screen.getByRole("heading", { level: 1, name: "Runtimes" }),
      ).toBeInTheDocument(),
    );
  });

  it("anchors a full-width shell and a collapsible left sidebar", async () => {
    mockHealthyBackend();
    const user = userEvent.setup();
    renderApp();

    const shell = document.querySelector("[data-shell='full-width']");
    expect(shell).not.toBeNull();
    expect(shell?.className).not.toMatch(/max-w-/);
    expect(document.querySelector(".max-w-6xl")).not.toBeInTheDocument();

    const nav = screen.getByRole("navigation", { name: /primary/i });
    const main = screen.getByRole("main");
    expect(nav.compareDocumentPosition(main) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(main).toHaveAttribute("data-form-measure", "40rem");

    const collapse = screen.getByRole("button", { name: "Collapse sidebar" });
    expect(collapse).toHaveAttribute("aria-controls", "app-sidebar");
    expect(collapse).toHaveAttribute("aria-expanded", "true");

    await user.click(collapse);
    expect(screen.getByRole("button", { name: "Expand sidebar" })).toHaveAttribute(
      "aria-expanded",
      "false",
    );
    expect(nav).toHaveClass("md:hidden");

    await user.click(screen.getByRole("button", { name: "Expand sidebar" }));
    expect(screen.getByRole("button", { name: "Collapse sidebar" })).toHaveAttribute(
      "aria-expanded",
      "true",
    );
  });

  it("toggles the mobile navigation menu for narrow viewports", async () => {
    mockHealthyBackend();
    const user = userEvent.setup();
    renderApp();

    const toggle = screen.getByRole("button", { name: /menu/i });
    expect(toggle).toHaveAttribute("aria-expanded", "false");

    await user.click(toggle);
    expect(toggle).toHaveAttribute("aria-expanded", "true");

    await user.click(toggle);
    expect(toggle).toHaveAttribute("aria-expanded", "false");
  });

  it("exposes a skip link and a labelled main region for keyboard users", () => {
    mockHealthyBackend();
    renderApp();

    expect(
      screen.getByRole("link", { name: /skip to main content/i }),
    ).toHaveAttribute("href", "#main-content");
    expect(screen.getByRole("main")).toHaveAttribute("id", "main-content");
  });

  it("makes no network call other than the approved scaffold health endpoint", async () => {
    const fetchSpy = vi.spyOn(globalThis, "fetch").mockResolvedValue(
      new Response(JSON.stringify(health), {
        status: 200,
        headers: { "Content-Type": "application/json" },
      }),
    );

    // Databases, Canonical Mapper, Pipelines and Runtimes call the typed API
    // endpoints for their explicitly labeled partial workflows, so they are
    // exercised separately (see DatabasesPage.test, CanonicalMapperPage.test,
    // PipelinesPage.test and RuntimesPage.test). The remaining inert pages must
    // issue no request beyond health.
    for (const module of MODULES.filter(
      (entry) =>
        entry.path !== "/" &&
        entry.id !== "databases" &&
        entry.id !== "canonical-mapper" &&
        entry.id !== "pipelines" &&
        entry.id !== "runtimes",
    )) {
      renderApp(module.path);
      await screen.findByRole("heading", { level: 1, name: module.label });
    }

    for (const [url] of fetchSpy.mock.calls) {
      expect(String(url)).toBe("/api/v1/health");
    }
  });
});
