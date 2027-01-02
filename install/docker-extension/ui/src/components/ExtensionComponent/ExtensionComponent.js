import React, { useState, useEffect, useRef } from "react";
import { Typography, Button, Tooltip, Grid } from "@mui/material";
import OpenInNewIcon from "@mui/icons-material/OpenInNew";
import Tour from "../Walkthrough/Tour";
import PublishIcon from "../../assets/design";
import { Avatar } from "@mui/material";
import Meshery from "../../img/SVGs/meshery";
import MesheryIcon from "../../img/meshery-logo/CustomMesheryLogo";
import { DockerMuiThemeProvider } from "@docker/docker-mui-theme";
import CssBaseline from "@mui/material/CssBaseline";
import { LoadComp } from "../LoadingComponent/LoadComp";
import {
  LoadingDiv,
  AccountDiv,
  ExtensionWrapper,
  LinkButton,
  ComponentWrapper,
  SectionWrapper,
  VersionText,
  LogoutButton,
  StyledButton,
  StyledLink,
  MeshModels,
  PublishCard,
} from "./styledComponents";
import { MesheryAnimation } from "../MesheryAnimation/MesheryAnimation";
import { randomApplicationNameGenerator } from "../../utils";
import CatalogChart from "../Catalog/Chart";
import {
  CatalogCard,
  FeedbackButton,
  SistentThemeProviderWithoutBaseLine,
} from "@sistent/sistent";
import {
  MESHMAP,
  providerUrl,
  SELECTED_PROVIDER_NAME,
} from "../utils/constants";

const AuthenticatedMsg = "Authenticated";
const UnauthenticatedMsg = "Unauthenticated";
const proxyUrl = "http://127.0.0.1:7877";
const httpDelete = "DELETE";
const httpPost = "POST";

// fetch resolves on HTTP errors too, so reject those rather than let an error body
// be stored as if it were the requested data.
const fetchJson = (url) =>
  fetch(url).then((res) => {
    if (!res.ok) {
      throw new Error(`Request to ${url} failed with status ${res.status}`);
    }
    return res.json();
  });

// The content is rendered as a list, so treat a missing or malformed one as empty.
const fetchCatalog = (kind) => {
  const key = `${kind}s`;
  return fetchJson(`${providerUrl}/api/catalog/content/${kind}`).then(
    (body) => ({ [key]: Array.isArray(body?.[key]) ? body[key] : [] }),
  );
};

const useThemeDetector = () => {
  const getCurrentTheme = () =>
    window.matchMedia("(prefers-color-scheme: dark)").matches;
  const [isDarkTheme, setIsDarkTheme] = useState(getCurrentTheme());
  const mqListener = (e) => {
    setIsDarkTheme(e.matches);
  };

  useEffect(() => {
    const darkThemeMq = window.matchMedia("(prefers-color-scheme: dark)");
    darkThemeMq.addListener(mqListener);
    return () => darkThemeMq.removeListener(mqListener);
  }, []);
  return isDarkTheme;
};

const ExtensionsComponent = () => {
  const [isHovered, setIsHovered] = useState(false);
  const isDarkTheme = useThemeDetector();
  const [isLoggedIn, setIsLoggedIn] = useState(false);
  const [user, setUser] = useState("");
  // Counts logouts, so a response requested before one can be ignored after it.
  const session = useRef(0);
  const [token, setToken] = useState();
  const [changing, isChanging] = useState(false);
  const [catalogDesigns, setCatalogDesigns] = useState(null);
  const [filter, setFilter] = useState(null);
  const [userDesigns, setUserDesigns] = useState(null);
  const [mesheryVersion, setMesheryVersion] = useState(null);

  const logout = () => {
    fetch(proxyUrl + "/token", { method: httpDelete })
      .then(console.log)
      .catch(console.error);
  };

  const onSubmit = async (feedback) => {
    const userFeedbackRequestBody = {
      scope: feedback?.label,
      message: feedback?.message,
      page_location: "",
      metadata: {},
    };
    fetch(`${providerUrl}` + "/api/identity/users/notify/feedback", {
      method: httpPost,
      body: userFeedbackRequestBody,
    })
      .then(console.log)
      .catch(console.error);

    // if (resp.error) {
    //   window.ddClient.desktopUI.toast.error(
    //     "Error submitting feedback. Check your Internet connection and try again."
    //   );
    //   return;
    // }
    // window.ddClient.desktopUI.toast.success("Thank you! We have received your feedback.");
  };

  useEffect(() => {
    let ws = new WebSocket("ws://127.0.0.1:7877/ws");
    ws.onmessage = (msg) => {
      if (msg.data === AuthenticatedMsg) setIsLoggedIn(true);
      if (msg.data === UnauthenticatedMsg) {
        session.current += 1;
        setIsLoggedIn(false);
        // Do not carry this profile into the next user's session.
        setUser("");
      }
    };
    return () => ws.close();
  }, []);

  // Event Interceptor to redirect all external links
  useEffect(() => {
    const handleLinkClick = (event) => {
      const target = event.target.closest("a");

      // Ensure the target is an anchor tag with a valid href and external link
      if (target && target.href && target.href.startsWith("http")) {
        event.preventDefault();
        window.ddClient.host.openExternal(target.href);
      }
    };

    // Attach the event listener to a specific container (if possible), or use document
    const container = document.getElementById("root") || document;
    container.addEventListener("click", handleLinkClick);

    // Cleanup the event listener on unmount
    return () => {
      container.removeEventListener("click", handleLinkClick);
    };
  }, []);

  useEffect(() => {
    const requestedIn = session.current;
    const isCurrentSession = () => session.current === requestedIn;
    fetch(proxyUrl + "/token")
      .then((res) => res.text())
      .then((res) => {
        if (!isCurrentSession()) return;
        setToken(res);
        if (res !== "null") {
          setIsLoggedIn(true);

          fetchJson(proxyUrl + "/api/user")
            .then((profile) => {
              if (isCurrentSession()) setUser(profile);
            })
            .catch(console.error);
          fetch(proxyUrl + "/api/system/version")
            .then((result) => result.text())
            .then((result) => setMesheryVersion(JSON.parse(result)?.build))
            .catch(console.error);
          fetchCatalog("pattern").then(setCatalogDesigns).catch(console.error);
          fetchCatalog("filter").then(setFilter).catch(console.error);
        }
      })
      .catch(console.error);
  }, [isLoggedIn]);

  useEffect(() => {
    if (user?.id) {
      fetch(`${providerUrl}/api/catalog/content/pattern?userid=${user?.id}`)
        .then((result) => result.text())
        .then((result) => {
          setUserDesigns(JSON.parse(result));
        })
        .catch(console.error);
    }
  }, [user]);

  const onMouseOver = (e) => {
    let target = e.target.closest("div");
    target.style.transition = "all .5s";
    target.style.transform = "scale(1)";
  };
  const onMouseOut = (e) => {
    setIsHovered(!isHovered);
    let target = e.target.closest("div");
    target.style.transition = "all .8s";
    target.style.transform = "scale(1)";
  };
  const onClick = (e) => {
    let target = e.target.closest("div");
    target.style.transition = "all .2s";
    target.style.transform = "scale(0.8)";
    isChanging(true);
    setIsHovered(true);
  };

  const handleImport = () => {
    const file = document.getElementById("upload-button").files[0];
    if (!/\.ya?ml$/i.test(file.name)) {
      window.ddClient.desktopUI.toast.error(
        "Please choose a .yaml or .yml compose file.",
      );
      return;
    }
    const reader = new FileReader();
    reader.addEventListener("load", (event) => {
      const name = randomApplicationNameGenerator();
      // Meshery Server decodes `file` from an array of bytes, as Meshery UI sends it,
      // and validates the file extension case-sensitively.
      const body = JSON.stringify({
        name,
        fileName: file.name.replace(/\.ya?ml$/i, (ext) => ext.toLowerCase()),
        file: Array.from(new Uint8Array(event.target.result)),
      });

      fetch(proxyUrl + "/api/pattern/import", {
        method: "POST",
        headers: {
          // The server decodes the body as JSON whatever this says. A JSON type would
          // trigger a CORS preflight, which the server rejects on this route.
          "Content-Type": "application/x-www-form-urlencoded;charset=UTF-8",
        },
        body,
      })
        .then((res) => {
          // fetch resolves on HTTP errors too, so a refused import needs its own check.
          if (!res.ok) {
            throw new Error(`Import failed with status ${res.status}`);
          }
          window.ddClient.desktopUI.toast.success(
            "Compose file has been uploaded with name: " + name,
          );
        })
        .catch(() =>
          window.ddClient.desktopUI.toast.error(
            "Some error occured while uploading the compose file.",
          ),
        );
    });
    reader.readAsArrayBuffer(file);
  };

  const OpenDocs = () => {
    window.ddClient.host.openExternal(
      `https://docs.meshery.io/installation/docker/docker-extension`,
    );
  };

  const userName =
    [user?.firstName, user?.lastName].filter(Boolean).join(" ") || user?.email;

  return (
    <DockerMuiThemeProvider>
      <CssBaseline />
      {changing && (
        <LoadingDiv sx={{ opacity: "1" }}>
          <LoadComp />
        </LoadingDiv>
      )}
      <ComponentWrapper sx={{ opacity: changing ? "0.3" : "1" }}>
        <SistentThemeProviderWithoutBaseLine>
          <StyledButton
            size="small"
            onClick={() => OpenDocs()}
            style={{
              position: "absolute",
              top: "-8px",
              right: "55px",
            }}
          >
            Docs
          </StyledButton>
        </SistentThemeProviderWithoutBaseLine>
        {isLoggedIn && <Tour />}
        <div
          style={{
            display: "flex",
            justifyContent: "space-evenly",
          }}
        >
          <div>
            <MesheryIcon CustomColor={isDarkTheme ? "white" : "#3C494F"} />

            <Typography sx={{ margin: "auto", paddingTop: "1rem" }}>
              Design and operate your cloud native deployments with the
              extensible management plane, Meshery.
            </Typography>
          </div>
        </div>

        <SectionWrapper>
          <ExtensionWrapper
            className="third-step"
            sx={{ backgroundColor: isDarkTheme ? "#393F49" : "#D7DADE" }}
          >
            <AccountDiv>
              <div style={{ marginBottom: "0.5rem" }}>
                <a
                  style={{ textDecoration: "none" }}
                  href={
                    token &&
                    `http://localhost:9081/api/user/token?token=${token}&provider=${SELECTED_PROVIDER_NAME}`
                  }
                >
                  {isLoggedIn ? (
                    <div
                      onMouseEnter={() => setIsHovered(!isHovered)}
                      onMouseLeave={onMouseOut}
                      onClick={onClick}
                      onMouseOver={onMouseOver}
                    >
                      {isHovered ? (
                        <MesheryAnimation height={70} width={72} />
                      ) : (
                        <Meshery height={70} width={72} />
                      )}
                    </div>
                  ) : (
                    <Meshery height={70} width={72} />
                  )}
                </a>
                {isLoggedIn ? (
                  <LinkButton>
                    <StyledLink
                      style={{ textDecoration: "none", color: "white" }}
                      href={
                        token &&
                        `http://localhost:9081/api/user/token?token=${token}&provider=${SELECTED_PROVIDER_NAME}`
                      }
                    >
                      Launch Meshery
                    </StyledLink>
                  </LinkButton>
                ) : (
                  ""
                )}
              </div>
              {!isLoggedIn ? (
                <StyledButton
                  sx={{ marginTop: "0.3rem" }}
                  variant="contained"
                  disabled={isLoggedIn}
                  color="primary"
                  component="span"
                  onClick={() => {
                    const url =
                      providerUrl +
                      "?source=aHR0cDovL2xvY2FsaG9zdDo3ODc3L3Rva2VuL3N0b3Jl&provider_version=v0.3.14";
                    console.log("provider url", url);
                    window.ddClient.host.openExternal(url);
                  }}
                >
                  Login
                </StyledButton>
              ) : (
                <></>
              )}
            </AccountDiv>
          </ExtensionWrapper>
          {isLoggedIn && (
            <ExtensionWrapper
              className="second-step"
              sx={{ backgroundColor: isDarkTheme ? "#393F49" : "#D7DADE" }}
            >
              <AccountDiv>
                <Typography
                  sx={{ marginBottom: "2rem", whiteSpace: " nowrap" }}
                >
                  Import Compose App
                </Typography>
                <div style={{ paddingBottom: "2rem" }}>
                  <label htmlFor="upload-button">
                    <StyledButton
                      variant="contained"
                      color="primary"
                      disabled={!isLoggedIn}
                      aria-label="Upload Button"
                      component="span"
                    >
                      <input
                        id="upload-button"
                        type="file"
                        accept=".yaml, .yml"
                        hidden
                        name="upload-button"
                        onChange={handleImport}
                      />
                      Browse...
                    </StyledButton>
                  </label>
                </div>
              </AccountDiv>
            </ExtensionWrapper>
          )}
          {!isLoggedIn ? (
            <div sx={{ display: "none" }}></div>
          ) : (
            <div>
              <ExtensionWrapper
                className="third-step"
                sx={{ backgroundColor: isDarkTheme ? "#393F49" : "#D7DADE" }}
              >
                <AccountDiv>
                  <div
                    style={{
                      display: "flex",
                      flexDirection: "column",
                      alignItems: "center",
                    }}
                  >
                    {userName && (
                      <Typography
                        sx={{
                          display: "flex",
                          flexDirection: "column",
                          alignItems: "center",
                          marginBottom: "1.5rem",
                        }}
                      >
                        {userName}
                        <Avatar
                          src={user?.avatarUrl}
                          sx={{
                            width: "5rem",
                            height: "5rem",
                            marginTop: "1.5rem",
                          }}
                        />
                      </Typography>
                    )}
                    <LogoutButton
                      variant="p"
                      component="p"
                      style={{
                        transform: "none",
                      }}
                    >
                      <Button
                        onClick={logout}
                        color="secondary"
                        component="span"
                        variant="contained"
                      >
                        Logout
                      </Button>
                    </LogoutButton>
                  </div>
                </AccountDiv>
              </ExtensionWrapper>
            </div>
          )}
        </SectionWrapper>
        {isLoggedIn && (
          <SectionWrapper>
            <CatalogChart
              filter={filter}
              pattern={catalogDesigns}
              isTheme={isDarkTheme}
            />
            <Grid
              sx={{
                backgroundColor: isDarkTheme ? "#666A75" : "#D7DADE",
                borderRadius: "15px",
                height: "28rem",
                display: "flex",
                justifyContent: "center",
                marginTop: "20px",
              }}
            >
              <div
                style={{
                  paddingTop: isLoggedIn ? "1.2rem" : null,
                  margin: "10px 0",
                  width: "max-content",
                }}
              >
                <ExtensionWrapper
                  className="first-step"
                  sx={{
                    height: ["22rem", "17rem", "14rem"],
                  }}
                >
                  {catalogDesigns?.patterns?.length > 0 ? (
                    <div>
                      <Typography
                        variant="h5"
                        sx={{ padding: "8rem 0 1rem 0", fontWeight: "bold" }}
                      >
                        Designs
                      </Typography>
                      <MeshModels>
                        {catalogDesigns?.patterns
                          ?.slice(0, 2)
                          .map((pattern, index) => {
                            const patternType =
                              pattern.catalogData?.type || "deployment";
                            return (
                              <SistentThemeProviderWithoutBaseLine>
                                <CatalogCard
                                  onCardClick={() => {
                                    window.ddClient.host.openExternal(
                                      `${providerUrl}/catalog/content/catalog/${pattern?.id}`,
                                    );
                                  }}
                                  pattern={pattern}
                                  key={`design-${index}`}
                                  patternType={patternType}
                                  catalog={true}
                                  cardHeight="18rem"
                                  cardWidth="15rem"
                                />
                              </SistentThemeProviderWithoutBaseLine>
                            );
                          })}
                      </MeshModels>
                      <StyledButton
                        onClick={() => {
                          window.ddClient.host.openExternal(
                            `${providerUrl}/catalog`,
                          );
                        }}
                      >
                        View all catalog
                      </StyledButton>
                    </div>
                  ) : (
                    <div>
                      <Typography
                        variant="h5"
                        sx={{ padding: "3rem 0 1rem 0", fontWeight: "bold" }}
                      >
                        Designs
                      </Typography>
                      <a
                        href={
                          user?.roleNames?.includes(MESHMAP)
                            ? "https://playground.meshery.io/extension/meshmap"
                            : "https://play.meshery.io"
                        }
                        style={{ textDecoration: "none" }}
                      >
                        <PublishCard>
                          <PublishIcon width={"60"} height={"60"} />
                          <h5>Publish your own design</h5>
                        </PublishCard>
                      </a>
                    </div>
                  )}
                </ExtensionWrapper>
              </div>
            </Grid>
          </SectionWrapper>
        )}

        <SectionWrapper>
          {isLoggedIn && (
            <div style={{ paddingTop: isLoggedIn ? "1.2rem" : null }}>
              <Tooltip title="Meshery Server version">
                <VersionText variant="span" component="span" align="end">
                  {mesheryVersion}
                </VersionText>
              </Tooltip>
              <a
                href={`https://docs.meshery.io/project/releases/${mesheryVersion}`}
                target="_blank"
                rel="noreferrer"
                style={{ color: isDarkTheme ? "white" : "black" }}
              >
                <OpenInNewIcon
                  style={{ width: "0.85rem", verticalAlign: "middle" }}
                />
              </a>
            </div>
          )}
        </SectionWrapper>

        {/*

        // Feedback component is comment currently because the api required to use this authentication error

        <SistentThemeProviderWithoutBaseLine>
          <FeedbackButton
            containerStyles={{ zIndex: 10 }}
            renderPosition="right-middle"
            onSubmit={onSubmit}
          />
        </SistentThemeProviderWithoutBaseLine>

        */}
      </ComponentWrapper>
    </DockerMuiThemeProvider>
  );
};

export default ExtensionsComponent;
