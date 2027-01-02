import React, { useCallback, useEffect, useState } from "react";
import { Typography } from "@mui/material";
import { StyledButton } from "./styledComponents";

/**
 * Parses JSON output from `docker compose ls --all --format json`.
 */
export const parseComposeAppsOutput = (stdout) => {
  if (!stdout || typeof stdout !== "string") {
    return [];
  }
  try {
    const parsed = JSON.parse(stdout);
    if (!Array.isArray(parsed)) {
      return [];
    }
    return parsed
      .filter((item) => item && typeof item.Name === "string" && item.Name.trim() !== "")
      .map((item) => ({
        name: item.Name.trim(),
        status: typeof item.Status === "string" ? item.Status : "unknown",
        configFiles: typeof item.ConfigFiles === "string" ? item.ConfigFiles : "",
      }));
  } catch {
    return [];
  }
};

/**
 * Converts a comma-separated Compose `ConfigFiles` string into `-f <file>` argv pairs.
 */
export const getComposeConfigArgs = (configFiles) => {
  if (!configFiles || typeof configFiles !== "string") {
    return [];
  }
  return configFiles
    .split(",")
    .map((file) => file.trim())
    .filter(Boolean)
    .flatMap((file) => ["-f", file]);
};

const encodeUtf8 = (text) => {
  if (typeof TextEncoder !== "undefined") {
    return new TextEncoder().encode(text);
  }
  const encoded = encodeURIComponent(text).replace(/%([0-9A-F]{2})/g, (_, hex) =>
    String.fromCharCode(parseInt(hex, 16)),
  );
  return Uint8Array.from(encoded, (ch) => ch.charCodeAt(0));
};

/**
 * Uploads raw Compose YAML bytes to Meshery Server's pattern import endpoint.
 */
export const importComposeAppBytes = async ({
  proxyUrl,
  name,
  fileName,
  bytes,
}) => {
  const normalizedFileName = fileName.replace(/\.ya?ml$/i, (ext) =>
    ext.toLowerCase(),
  );
  const body = JSON.stringify({
    name,
    fileName: normalizedFileName,
    file: Array.from(bytes),
  });

  const res = await fetch(proxyUrl + "/api/pattern/import", {
    method: "POST",
    headers: {
      // The server decodes the body as JSON whatever this says. A JSON type would
      // trigger a CORS preflight, which the server rejects on this route.
      "Content-Type": "application/x-www-form-urlencoded;charset=UTF-8",
    },
    body,
  });

  if (!res.ok) {
    throw new Error(`Import failed with status ${res.status}`);
  }
  return res;
};

const ComposeAppsList = ({ proxyUrl, isDarkTheme, isLoggedIn }) => {
  const [composeApps, setComposeApps] = useState([]);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState("");
  const [importingNames, setImportingNames] = useState(() => new Set());

  const loadComposeApps = useCallback(async () => {
    const exec = window.ddClient?.docker?.cli?.exec;
    if (typeof exec !== "function") {
      setComposeApps([]);
      setError("Docker Compose CLI is unavailable in this environment.");
      return;
    }

    setLoading(true);
    setError("");
    try {
      const result = await exec("compose", [
        "ls",
        "--all",
        "--format",
        "json",
      ]);
      if (result?.stderr && !result?.stdout) {
        throw new Error(result.stderr);
      }
      setComposeApps(parseComposeAppsOutput(result?.stdout));
    } catch {
      setComposeApps([]);
      setError("Unable to list local Docker Compose apps.");
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    if (isLoggedIn) {
      loadComposeApps();
    }
  }, [isLoggedIn, loadComposeApps]);

  const handleImportExisting = async (app) => {
    const exec = window.ddClient?.docker?.cli?.exec;
    if (typeof exec !== "function") {
      window.ddClient?.desktopUI?.toast?.error?.(
        "Docker Compose CLI is unavailable.",
      );
      return;
    }

    setImportingNames((prev) => {
      const next = new Set(prev);
      next.add(app.name);
      return next;
    });
    try {
      const configArgs = getComposeConfigArgs(app.configFiles);
      const args = [
        "-p",
        app.name,
        ...configArgs,
        "config",
        "--no-interpolate",
      ];
      const result = await exec("compose", args);
      const yaml = result?.stdout || "";
      if (!yaml.trim()) {
        throw new Error(
          result?.stderr || `No compose configuration returned for ${app.name}.`,
        );
      }

      const bytes = encodeUtf8(yaml);
      await importComposeAppBytes({
        proxyUrl,
        name: app.name,
        fileName: `${app.name}.yaml`,
        bytes,
      });

      window.ddClient?.desktopUI?.toast?.success?.(
        `Compose app "${app.name}" has been imported.`,
      );
    } catch {
      window.ddClient?.desktopUI?.toast?.error?.(
        `Failed to import Compose app "${app.name}".`,
      );
    } finally {
      setImportingNames((prev) => {
        const next = new Set(prev);
        next.delete(app.name);
        return next;
      });
    }
  };

  if (!isLoggedIn) {
    return null;
  }

  return (
    <div
      style={{
        backgroundColor: isDarkTheme ? "#393F49" : "#D7DADE",
        borderRadius: "20px",
        padding: "1.5rem 2rem",
        margin: "1rem",
        width: "100%",
        maxWidth: "46rem",
        textAlign: "left",
      }}
    >
      <div
        style={{
          display: "flex",
          justifyContent: "space-between",
          alignItems: "center",
          marginBottom: "1rem",
        }}
      >
        <Typography variant="h6" sx={{ fontWeight: "bold" }}>
          Existing Compose Apps
        </Typography>
        <StyledButton
          type="button"
          onClick={loadComposeApps}
          disabled={loading}
          style={{ marginTop: 0, padding: "6px 14px" }}
        >
          {loading ? "Refreshing..." : "Refresh"}
        </StyledButton>
      </div>

      {error ? (
        <Typography variant="body2">{error}</Typography>
      ) : loading && composeApps.length === 0 ? (
        <Typography variant="body2">Loading Compose apps...</Typography>
      ) : composeApps.length === 0 ? (
        <Typography variant="body2">
          No existing Docker Compose apps found.
        </Typography>
      ) : (
        <div style={{ display: "flex", flexDirection: "column", gap: "0.75rem" }}>
          {composeApps.map((app) => (
            <div
              key={app.name}
              style={{
                display: "flex",
                justifyContent: "space-between",
                alignItems: "center",
                gap: "1rem",
                padding: "0.75rem 1rem",
                borderRadius: "10px",
                backgroundColor: isDarkTheme ? "#2B3038" : "#ECEFF1",
              }}
            >
              <div style={{ minWidth: 0 }}>
                <Typography
                  variant="subtitle1"
                  sx={{ fontWeight: 600, wordBreak: "break-word" }}
                >
                  {app.name}
                </Typography>
                <Typography variant="caption">{app.status}</Typography>
              </div>
              <StyledButton
                type="button"
                onClick={() => handleImportExisting(app)}
                disabled={importingNames.has(app.name)}
                style={{ marginTop: 0, padding: "6px 14px" }}
              >
                {importingNames.has(app.name) ? "Importing..." : "Import"}
              </StyledButton>
            </div>
          ))}
        </div>
      )}
    </div>
  );
};

export default ComposeAppsList;
