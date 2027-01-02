import React from "react";
import "@testing-library/jest-dom";
import { act, render, screen, waitFor } from "@testing-library/react";
import ExtensionComponent from "./ExtensionComponent";

jest.mock("@docker/docker-mui-theme", () => ({
  DockerMuiThemeProvider: ({ children }) => children,
}));
jest.mock("@sistent/sistent", () => ({
  SistentThemeProviderWithoutBaseLine: ({ children }) => children,
  CatalogCard: ({ pattern, patternType }) => (
    <div data-testid="catalog-card">{`${pattern.name}: ${patternType}`}</div>
  ),
}));
jest.mock("../Chart/BBChart", () => () => null);
jest.mock("billboard.js", () => ({ bar: () => "bar" }));
jest.mock("../Walkthrough/Tour", () => () => null);
jest.mock("../MesheryAnimation/MesheryAnimation", () => ({
  MesheryAnimation: () => null,
}));

const user = {
  id: "9f5b8a52-0d1c-4f0e-8a55-0b9f4f2f7c11",
  firstName: "Ada",
  lastName: "Lovelace",
  email: "ada@example.com",
  avatarUrl: "https://example.com/ada.png",
};
const catalog = {
  patterns: [
    { id: "1", name: "Policy", catalogData: { type: "security" } },
    { id: "2", name: "Untyped", catalogData: {} },
  ],
};

const respond = (body, status = 200) => ({
  ok: status < 400,
  status,
  text: async () => (typeof body === "string" ? body : JSON.stringify(body)),
  json: async () => body,
});

const mockApi = (overrides = {}) => {
  const routes = {
    "/token": respond("a-token"),
    "/api/user": respond(user),
    "/api/system/version": respond({ build: "v1.0.0" }),
    "/api/catalog/content/pattern": respond(catalog),
    "/api/catalog/content/filter": respond({ filters: [] }),
    ...overrides,
  };
  global.fetch = jest.fn(async (url) => routes[new URL(url).pathname]);
};

let socket;
const receive = (data) => act(async () => socket.onmessage({ data }));

describe("ExtensionComponent", () => {
  beforeEach(() => {
    window.matchMedia = () => ({
      matches: false,
      addListener: () => {},
      removeListener: () => {},
    });
    global.WebSocket = class {
      constructor() {
        socket = this;
      }
      close() {}
    };
    jest.spyOn(console, "error").mockImplementation(() => {});
  });

  afterEach(() => jest.restoreAllMocks());

  it("shows the logged-in user's name and avatar", async () => {
    mockApi();
    const { container } = render(<ExtensionComponent />);

    expect(await screen.findByText("Ada Lovelace")).toBeInTheDocument();
    await waitFor(() =>
      expect(
        container.querySelector(`img[src="${user.avatarUrl}"]`),
      ).toBeInTheDocument(),
    );
  });

  it("falls back to the email when the user has no name", async () => {
    mockApi({
      "/api/user": respond({ ...user, firstName: "", lastName: "" }),
    });
    render(<ExtensionComponent />);

    expect(await screen.findByText(user.email)).toBeInTheDocument();
  });

  it("does not show the previous user after logout when the next user fails to load", async () => {
    mockApi();
    render(<ExtensionComponent />);
    expect(await screen.findByText("Ada Lovelace")).toBeInTheDocument();

    mockApi({ "/token": respond("null") });
    await receive("Unauthenticated");
    expect(screen.getByText("Login")).toBeInTheDocument();

    mockApi({ "/api/user": respond({ error: "unavailable" }, 503) });
    await receive("Authenticated");
    expect(await screen.findByText("Logout")).toBeInTheDocument();
    await waitFor(() =>
      expect(console.error).toHaveBeenCalledWith(
        expect.objectContaining({
          message: expect.stringMatching(/api\/user .*503/),
        }),
      ),
    );
    expect(screen.queryByText("Ada Lovelace")).not.toBeInTheDocument();
  });

  it.each([
    ["fails to load", respond({ error: "unavailable" }, 503), null],
    [
      "has loaded",
      respond({ ...user, firstName: "Grace", lastName: "Hopper" }),
      "Grace Hopper",
    ],
  ])(
    "ignores a profile that arrives after logout when the next user %s",
    async (_, nextProfile, nextName) => {
      let sendLateProfile;
      const lateProfile = new Promise((resolve) => {
        sendLateProfile = () => resolve(respond(user));
      });
      mockApi({ "/api/user": lateProfile });
      render(<ExtensionComponent />);
      expect(await screen.findByText("Logout")).toBeInTheDocument();

      mockApi({ "/token": respond("null") });
      await receive("Unauthenticated");
      expect(screen.getByText("Login")).toBeInTheDocument();

      mockApi({ "/api/user": nextProfile });
      await receive("Authenticated");
      expect(await screen.findByText("Logout")).toBeInTheDocument();
      if (nextName) {
        expect(await screen.findByText(nextName)).toBeInTheDocument();
      }

      await act(async () => sendLateProfile());
      expect(screen.queryByText("Ada Lovelace")).not.toBeInTheDocument();
      if (nextName) {
        expect(screen.getByText(nextName)).toBeInTheDocument();
      }
    },
  );

  it("keeps the profile when the token request after login fails", async () => {
    mockApi();
    const api = global.fetch;
    let tokenRequests = 0;
    global.fetch = jest.fn(async (url) => {
      if (url.endsWith("/token") && ++tokenRequests > 1) {
        throw new Error("token request failed");
      }
      return api(url);
    });
    render(<ExtensionComponent />);

    await waitFor(() =>
      expect(console.error).toHaveBeenCalledWith(
        expect.objectContaining({ message: "token request failed" }),
      ),
    );
    expect(await screen.findByText("Ada Lovelace")).toBeInTheDocument();
  });

  it("labels each design with its own catalog type", async () => {
    mockApi();
    render(<ExtensionComponent />);

    const cards = await screen.findAllByTestId("catalog-card");
    expect(cards.map((card) => card.textContent)).toEqual([
      "Policy: security",
      "Untyped: deployment",
    ]);
  });

  it("ignores the body of a failed catalog request", async () => {
    mockApi({ "/api/catalog/content/pattern": respond(catalog, 503) });
    render(<ExtensionComponent />);

    await waitFor(() =>
      expect(console.error).toHaveBeenCalledWith(
        expect.objectContaining({ message: expect.stringContaining("503") }),
      ),
    );
    expect(await screen.findByText("Ada Lovelace")).toBeInTheDocument();
    expect(screen.getByText("Publish your own design")).toBeInTheDocument();
    expect(screen.queryByTestId("catalog-card")).not.toBeInTheDocument();
  });

  it.each([
    ["designs", "missing", "pattern", {}],
    ["designs", "an object", "pattern", { patterns: { id: "1" } }],
    ["designs", "a string", "pattern", { patterns: "unavailable" }],
    ["filters", "missing", "filter", {}],
    ["filters", "an object", "filter", { filters: { id: "1" } }],
  ])("keeps the page usable when the list of %s is %s", async (...args) => {
    const [, , kind, body] = args;
    mockApi({ [`/api/catalog/content/${kind}`]: respond(body) });
    render(<ExtensionComponent />);

    expect(await screen.findByText("Ada Lovelace")).toBeInTheDocument();
    expect(screen.queryAllByTestId("catalog-card")).toHaveLength(
      kind === "pattern" ? 0 : catalog.patterns.length,
    );
  });
});
