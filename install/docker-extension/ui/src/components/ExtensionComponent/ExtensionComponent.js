import React, { useState, useEffect } from "react";
import { Typography, Button, Tooltip, Grid } from "@mui/material";
import OpenInNewIcon from "@mui/icons-material/OpenInNew";
// import ConsulIcon from '../../img/SVGs/consulIcon'
// import IstioIcon from '../../img/SVGs/IstioIcon'
// import KumaIcon from '../../img/SVGs/kumaIcon'
// import LinkerdIcon from '../../img/SVGs/linkerdIcon'
import Tour from "../Walkthrough/Tour";
import PublishIcon from "../../assets/design";
import { Avatar } from "@mui/material";
// import NginxIcon from '../../img/SVGs/nginxIcon'
// import AppmeshIcon from '../../img/SVGs/appmeshIcon'
// import CiliumIcon from '../../img/SVGs/ciliumIcon'
// import TraefikIcon from '../../img/SVGs/traefikIcon'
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

const proxyUrl = "http://127.0.0.1:7877";
// The proxy requires this header on state-changing and proxied requests. The
// secret is per install and fetched from the loopback-only /secret route.
const secretHeader = "X-Meshery-Extension-Secret";
const httpDelete = "DELETE";
const httpPost = "POST";

// const adapters = {
//   APP_MESH: {
//     displayName: 'App Mesh',
//     icon: <AppmeshIcon width={40} height={40} />,
//     name: 'APP_MESH',
//   },
//   CILIUM_SERVICE_MESH: {
//     displayName: 'Cilium',
//     icon: <CiliumIcon width={40} height={40} />,
//     name: 'CILIUM_SERVICE_MESH',
//   },
//   CONSUL: {
//     displayName: 'Consul',
//     icon: <ConsulIcon width={40} height={40} />,
//     name: 'CONSUL',
//   },
//   ISTIO: {
//     displayName: 'Istio',
//     icon: <IstioIcon width={40} height={40} />,
//     name: 'ISTIO',
//   },
//   KUMA: {
//     displayName: 'Kuma',
//     icon: <KumaIcon width={40} height={40} />,
//     name: 'KUMA',
//   },
//   LINKERD: {
//     displayName: 'Linkerd',
//     icon: <LinkerdIcon width={40} height={40} />,
//     name: 'LINKERD',
//   },
//   NGINX_SERVICE_MESH: {
//     displayName: 'NGINX',
//     icon: <NginxIcon width={38} height={40} />,
//     name: 'NGINX_SERVICE_MESH',
//   },
//   TRAEFIK_MESH: {
//     displayName: 'Traefix Mesh',
//     icon: <TraefikIcon width={40} height={40} />,
//     name: 'TRAEFIK_MESH',
//   },
// }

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
  // const [switchesState, setSwitchesState] = useState(null)
  const [isHovered, setIsHovered] = useState(false);
  const isDarkTheme = useThemeDetector();
  const [isLoggedIn, setIsLoggedIn] = useState(false);
  const [user, setUser] = useState("");
  const [secret, setSecret] = useState("");
  const [changing, isChanging] = useState(false);
  // const [emptystate, isEmptystate] = useState(true)
  // const [meshAdapters, setMeshAdapters] = useState(null)
  const [catalogDesigns, setCatalogDesigns] = useState(null);
  const [filter, setFilter] = useState(null);
  const [userDesigns, setUserDesigns] = useState(null);

  // useEffect(() => {
  //   if (meshAdapters && meshAdapters.length !== 0) {
  //     setSwitchesState(
  //       meshAdapters.map((adapter) => ({
  //         [adapter.name]: false,
  //       })),
  //     )
  //   }
  // }, [meshAdapters])
  const [mesheryVersion, setMesheryVersion] = useState(null);

  const logout = () => {
    fetch(proxyUrl + "/token", {
      method: httpDelete,
      headers: { [secretHeader]: secret },
    })
      .then(() => setIsLoggedIn(false))
      .catch(console.error);
  };

  const launchMeshery = () => {
    fetch(
      proxyUrl + "/token/launch?provider=" + encodeURIComponent(SELECTED_PROVIDER_NAME),
      { headers: { [secretHeader]: secret } },
    )
      .then((res) => {
        if (!res.ok) throw new Error("Could not create a Meshery launch link");
        return res.json();
      })
      .then(({ url }) => window.ddClient.host.openExternal(proxyUrl + url))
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
    fetch(proxyUrl + "/secret")
      .then((res) => {
        if (!res.ok) throw new Error("Could not obtain the extension secret");
        return res.text();
      })
      .then(setSecret)
      .catch(console.error);
  }, []);

  // /token reports only whether a session token is stored; poll it so a login
  // completed in the external browser shows up here.
  useEffect(() => {
    if (!secret) return undefined;
    let cancelled = false;
    const refresh = () =>
      fetch(proxyUrl + "/token")
        .then((res) => res.json())
        .then(({ stored }) => {
          if (!cancelled) setIsLoggedIn(Boolean(stored));
        })
        .catch(console.error);
    refresh();
    const interval = setInterval(refresh, 3000);
    return () => {
      cancelled = true;
      clearInterval(interval);
    };
  }, [secret]);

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
    if (!isLoggedIn || !secret) return;
    const headers = { [secretHeader]: secret };

    fetch(proxyUrl + "/api/user", { headers })
      .then((res) => res.text())
      .then((res) => {
        setUser(JSON.parse(res));
      })
      .catch(console.error);
    // fetch(proxyUrl + '/api/system/sync')
    //   .then((res) => res.json())
    //   .then((data) => {
    //     setMeshAdapters(data.meshAdapters)
    //     isEmptystate(false)
    //   })
    //   .catch(console.err)
    fetch(proxyUrl + "/api/system/version", { headers })
      .then((result) => result.text())
      .then((result) => setMesheryVersion(JSON.parse(result)?.build))
      .catch(console.error);
    fetch(`${providerUrl}/api/catalog/content/pattern`)
      .then((result) => result.text())
      .then((result) => {
        setCatalogDesigns(JSON.parse(result));
      })
      .catch(console.error);
    fetch(`${providerUrl}/api/catalog/content/filter`)
      .then((result) => result.text())
      .then((result) => {
        setFilter(JSON.parse(result));
      })
      .catch(console.error);
  }, [isLoggedIn, secret]);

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
  // const submitConfig = (mesh, deprovision = false, meshAdapters) => {
  //   const targetMesh = meshAdapters.find((msh) => msh.name === mesh)
  //   const deployQuery = targetMesh.ops.find((op) => !op.category).key
  //   const data = {
  //     adapter: targetMesh.adapter_location,
  //     query: deployQuery,
  //     namespace: 'default',
  //     customBody: '',
  //     deleteOp: deprovision ? 'on' : '',
  //   }

  //   const params = Object.keys(data)
  //     .map(
  //       (key) => `${encodeURIComponentkey)}=${encodeURIComponent(data[key])}`,
  //     )
  //     .join('&')
  //   fetch(proxyUrl + '/api/system/adapter/operation', {
  //     credentials: 'same-origin',
  //     method: 'POST',
  //     credentials: 'include',
  //     headers: {
  //       'Content-Type': 'application/x-www-form-urlencoded;charset=UTF-8',
  //     },
  //     mode: 'no-cors',
  //     body: params,
  //   })
  //     .then(() => {
  //       window.ddClient.desktopUI.toast.success(
  //         `Request received. ${deprovision ? 'Deprovisioning' : 'Provisioning'
  //         } Service Mesh...`,
  //       )
  //     })
  //     .catch(() => {
  //       window.ddClient.desktopUI.toast.error(
  //         `Could not ${deprovision ? 'Deprovision' : 'Provision'
  //         } the Service Mesh due to some error.`,
  //       )
  //     })
  // }

  const handleImport = () => {
    const file = document.getElementById("upload-button").files[0];
    // Create a reader
    const type = String(file.name);
    const reader = new FileReader();
    reader.addEventListener("load", (event) => {
      let body = { save: true };
      let name = randomApplicationNameGenerator();
      body = JSON.stringify({
        ...body,
        application_data: { name, application_file: event.target.result },
      });
      if (!(type.includes(".yaml") || type.includes(".yml"))) {
        window.ddClient.desktopUI.toast.error(
          "Some error occured while uploading the compose file. ",
        );
        return;
      }

      fetch(proxyUrl + "/api/application", {
        method: "POST",
        headers: {
          "Content-Type": "application/x-www-form-urlencoded;charset=UTF-8",
          [secretHeader]: secret,
        },
        body,
      })
        .then((res) => {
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
    reader.readAsText(file);
  };

  const OpenDocs = () => {
    window.ddClient.host.openExternal(
      `https://docs.meshery.io/installation/docker/docker-extension`,
    );
  };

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
                  style={{ textDecoration: "none", cursor: "pointer" }}
                  onClick={(event) => {
                    event.preventDefault();
                    if (isLoggedIn) launchMeshery();
                  }}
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
                      style={{ textDecoration: "none", color: "white", cursor: "pointer" }}
                      onClick={(event) => {
                        event.preventDefault();
                        launchMeshery();
                      }}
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
                    {user?.user_id && (
                      <Typography
                        sx={{
                          display: "flex",
                          flexDirection: "column",
                          alignItems: "center",
                          marginBottom: "1.5rem",
                        }}
                      >
                        {user?.user_id}
                        <Avatar
                          src={user?.avatar_url}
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
                  {catalogDesigns?.patterns.length > 0 ? (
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
                            let patternType =
                              pattern.catalog_data &&
                              pattern.catalog_data.type &&
                              pattern.catalog_data.type !== ""
                                ? pattern.catalog_data.type
                                : "deployment";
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
                          user?.role_names?.includes(MESHMAP)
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
