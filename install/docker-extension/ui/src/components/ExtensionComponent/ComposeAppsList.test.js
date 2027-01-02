import React from "react";
import "@testing-library/jest-dom";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import ComposeAppsList, {
  getComposeConfigArgs,
  parseComposeAppsOutput,
} from "./ComposeAppsList";

describe("ComposeAppsList helpers", () => {
  it("parses valid docker compose ls JSON output", () => {
    const stdout = JSON.stringify([
      {
        Name: "demo-app",
        Status: "running(2)",
        ConfigFiles: "/tmp/demo/docker-compose.yml",
      },
      {
        Name: " ",
        Status: "exited(1)",
        ConfigFiles: "",
      },
    ]);
    expect(parseComposeAppsOutput(stdout)).toEqual([
      {
        name: "demo-app",
        status: "running(2)",
        configFiles: "/tmp/demo/docker-compose.yml",
      },
    ]);
  });

  it("returns an empty array for empty or malformed JSON", () => {
    expect(parseComposeAppsOutput("")).toEqual([]);
    expect(parseComposeAppsOutput("{bad json")).toEqual([]);
    expect(parseComposeAppsOutput('{"Name":"not-an-array"}')).toEqual([]);
  });

  it("builds -f argument pairs from comma-separated config paths", () => {
    expect(
      getComposeConfigArgs(
        " /path/a/docker-compose.yml , , /path/a/override.yaml ",
      ),
    ).toEqual([
      "-f",
      "/path/a/docker-compose.yml",
      "-f",
      "/path/a/override.yaml",
    ]);
    expect(getComposeConfigArgs("")).toEqual([]);
  });
});

describe("ComposeAppsList component", () => {
  const proxyUrl = "http://127.0.0.1:7877";
  let execMock;
  let toastSuccessMock;
  let toastErrorMock;

  beforeEach(() => {
    execMock = jest.fn();
    toastSuccessMock = jest.fn();
    toastErrorMock = jest.fn();
    window.ddClient = {
      docker: {
        cli: {
          exec: execMock,
        },
      },
      desktopUI: {
        toast: {
          success: toastSuccessMock,
          error: toastErrorMock,
        },
      },
    };
    global.fetch = jest.fn();
  });

  afterEach(() => {
    delete window.ddClient;
    delete global.fetch;
  });

  it("lists discovered compose apps and imports one on click", async () => {
    const user = userEvent.setup();
    execMock
      .mockResolvedValueOnce({
        stdout: JSON.stringify([
          {
            Name: "web-stack",
            Status: "running(2)",
            ConfigFiles: "/apps/web/docker-compose.yml",
          },
        ]),
      })
      .mockResolvedValueOnce({
        stdout: "services:\n  web:\n    image: nginx\n",
      });
    global.fetch.mockResolvedValueOnce({ ok: true });

    render(
      <ComposeAppsList
        proxyUrl={proxyUrl}
        isDarkTheme={false}
        isLoggedIn={true}
      />,
    );

    expect(await screen.findByText("web-stack")).toBeInTheDocument();
    expect(screen.getByText("running(2)")).toBeInTheDocument();
    expect(execMock).toHaveBeenCalledWith("compose", [
      "ls",
      "--all",
      "--format",
      "json",
    ]);

    await user.click(screen.getByRole("button", { name: "Import" }));

    await waitFor(() => {
      expect(execMock).toHaveBeenCalledWith("compose", [
        "-p",
        "web-stack",
        "-f",
        "/apps/web/docker-compose.yml",
        "config",
        "--no-interpolate",
      ]);
      expect(global.fetch).toHaveBeenCalledWith(
        `${proxyUrl}/api/pattern/import`,
        expect.objectContaining({
          method: "POST",
          headers: {
            "Content-Type": "application/x-www-form-urlencoded;charset=UTF-8",
          },
        }),
      );
      expect(toastSuccessMock).toHaveBeenCalledWith(
        'Compose app "web-stack" has been imported.',
      );
    });

    const sentBody = JSON.parse(global.fetch.mock.calls[0][1].body);
    expect(sentBody.name).toBe("web-stack");
    expect(sentBody.fileName).toBe("web-stack.yaml");
    expect(Array.isArray(sentBody.file)).toBe(true);
    expect(sentBody.file.length).toBeGreaterThan(0);
  });

  it("shows an empty state when no compose apps exist", async () => {
    execMock.mockResolvedValueOnce({ stdout: "[]" });

    render(
      <ComposeAppsList
        proxyUrl={proxyUrl}
        isDarkTheme={false}
        isLoggedIn={true}
      />,
    );

    expect(
      await screen.findByText("No existing Docker Compose apps found."),
    ).toBeInTheDocument();
  });

  it("shows an error toast when importing a compose app fails", async () => {
    const user = userEvent.setup();
    execMock
      .mockResolvedValueOnce({
        stdout: JSON.stringify([
          {
            Name: "broken-app",
            Status: "exited(1)",
            ConfigFiles: "/apps/broken/docker-compose.yml",
          },
        ]),
      })
      .mockResolvedValueOnce({ stdout: "services:\n  db:\n    image: redis\n" });
    global.fetch.mockResolvedValueOnce({ ok: false, status: 500 });

    render(
      <ComposeAppsList
        proxyUrl={proxyUrl}
        isDarkTheme={false}
        isLoggedIn={true}
      />,
    );

    expect(await screen.findByText("broken-app")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Import" }));

    await waitFor(() => {
      expect(toastErrorMock).toHaveBeenCalledWith(
        'Failed to import Compose app "broken-app".',
      );
    });
  });

  it("refreshes the list when clicking Refresh", async () => {
    const user = userEvent.setup();
    execMock
      .mockResolvedValueOnce({ stdout: "[]" })
      .mockResolvedValueOnce({
        stdout: JSON.stringify([
          {
            Name: "new-app",
            Status: "running(1)",
            ConfigFiles: "/apps/new/compose.yaml",
          },
        ]),
      });

    render(
      <ComposeAppsList
        proxyUrl={proxyUrl}
        isDarkTheme={false}
        isLoggedIn={true}
      />,
    );

    expect(
      await screen.findByText("No existing Docker Compose apps found."),
    ).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "Refresh" }));
    expect(await screen.findByText("new-app")).toBeInTheDocument();
  });

  it("tracks pending imports independently for concurrent clicks", async () => {
    const user = userEvent.setup();
    let resolveAppA;
    let resolveAppB;
    const promiseA = new Promise((resolve) => {
      resolveAppA = resolve;
    });
    const promiseB = new Promise((resolve) => {
      resolveAppB = resolve;
    });

    execMock
      .mockResolvedValueOnce({
        stdout: JSON.stringify([
          {
            Name: "app-a",
            Status: "running(1)",
            ConfigFiles: "/apps/a/compose.yml",
          },
          {
            Name: "app-b",
            Status: "running(1)",
            ConfigFiles: "/apps/b/compose.yml",
          },
        ]),
      })
      .mockImplementationOnce(() => promiseA)
      .mockImplementationOnce(() => promiseB);
    global.fetch.mockResolvedValue({ ok: true });

    render(
      <ComposeAppsList
        proxyUrl={proxyUrl}
        isDarkTheme={false}
        isLoggedIn={true}
      />,
    );

    expect(await screen.findByText("app-a")).toBeInTheDocument();
    const buttons = screen.getAllByRole("button", { name: "Import" });
    await user.click(buttons[0]);
    await user.click(buttons[1]);

    expect(buttons[0]).toBeDisabled();
    expect(buttons[1]).toBeDisabled();

    resolveAppA({ stdout: "services:\n  a:\n    image: nginx\n" });
    await waitFor(() => {
      expect(buttons[0]).not.toBeDisabled();
    });
    expect(buttons[1]).toBeDisabled();

    resolveAppB({ stdout: "services:\n  b:\n    image: redis\n" });
    await waitFor(() => {
      expect(buttons[1]).not.toBeDisabled();
    });
  });
});
