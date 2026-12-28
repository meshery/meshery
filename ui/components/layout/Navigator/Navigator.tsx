import React, { useEffect, useMemo, useRef, useState } from 'react';
import Link from 'next/link';
import {
  CustomTooltip,
  ListItemIcon,
  Grow,
  ListItem,
  List,
  Collapse,
  Box,
  NoSsr,
  Zoom,
  HelpOutlinedIcon,
  LeftArrowIcon,
  ExternalLinkIcon as IconExternalLink,
  OpenInNewIcon,
  RemoveIcon,
  useTheme,
  SlackIcon,
  FileIcon,
  GithubIcon,
  DiscussForumIcon,
  ClickAwayListener,
} from '@sistent/sistent';
import ExtensionPointSchemaValidator from '../../../utils/ExtensionPointSchemaValidator';
import { cursorNotAllowed, disabledStyle } from '../../../css/disableComponent.styles';
import { ProviderUiAccessControl } from '../../../utils/disabledComponents';
import {
  CONFIGURATION,
  DASHBOARD,
  CATALOG,
  DESIGN,
  LIFECYCLE,
  SERVICE_MESH,
  TOGGLER,
} from '../../../constants/navigator';
import { iconSmall } from '../../../css/icons.styles';
import { CustomTextTooltip } from '../../meshery-mesh-interface/PatternService/CustomTextTooltip';
import {
  HideScrollbar,
  LinkContainer,
  ListIconSide,
  MainListIcon,
  MainLogo,
  MainLogoCollapsed,
  MainLogoText,
  MainLogoTextCollapsed,
  NavigatorList,
  NavigatorListItem,
  NavigatorListItemII,
  NavigatorListItemIII,
  RootDiv,
  SecondaryDivider,
  SideBarListItem,
  SideBarText,
  StyledListItem,
  NavigatorLink,
  NavigatorHelpIcons,
  HelpListItem,
  HelpButton,
  ChevronButtonWrapper,
  FixedSidebarFooter,
  SidebarDrawer,
  ExpandMore,
} from '../../general/style';
import { useMediaQuery } from '@sistent/sistent';
import { getProviderCapabilities, getSystemVersion } from '@/rtk-query/user';
import { useDispatch, useSelector } from 'react-redux';
import {
  toggleDrawer,
  updateBetaBadge,
  updateExtensionType,
  updateProviderCapabilities,
  updateTitle,
} from '@/store/slices/mesheryUi';
import { useRouter } from 'next/router';
import { setAdapter } from '@/store/slices/adapter';
import { getNavigatorComponents } from './navigatorComponents';
import MinimizedConsoles from '@/components/console/MinimizedConsoles';
import usePinnedNavItems from '@/utils/hooks/usePinnedNavItems';
import NavigatorFavorites, {
  buildParentIdMap,
  restoreFocusToMainNav,
  setElementMapRef,
} from './NavigatorFavorites';
import PinToggleButton, { NavRowWrapper } from './PinToggleButton';
import { isRouteActive } from './routeMatching';

const externalLinkIconStyle = { width: '17.76px', fontSize: '1.11rem' };

const activeIconFilter = 'invert(50%) sepia(30%) saturate(1000%) hue-rotate(120deg)';

const defaultVersionDetail = {
  build: '',
  latest: '',
  outdated: false,
  commitsha: '',
  release_channel: 'NA',
};

const findNavigatorItemByPath = (items, path) => {
  for (const item of items) {
    if (isRouteActive(path, item.href)) {
      return item;
    }

    if (item.children?.length) {
      const nestedItem = findNavigatorItemByPath(item.children, path);
      if (nestedItem) {
        return nestedItem;
      }
    }
  }

  return null;
};

const getLeafNavigatorItems = (items) => {
  const leaves = [];
  const traverse = (list) => {
    for (const item of list) {
      if (item.show === false) continue;
      const hasChildren = Array.isArray(item.children) && item.children.length > 0;
      if (!hasChildren && item.href && item.link) {
        leaves.push(item);
      }
      if (hasChildren && item.children) {
        traverse(item.children);
      }
    }
  };
  traverse(items);
  return leaves;
};

const buildAdapterChildren = (meshAdapters, category) => {
  if (!Array.isArray(meshAdapters) || typeof category !== 'string') {
    return [];
  }
  const normalizedCategory = category.toLowerCase();

  return meshAdapters.reduce((children, adapter) => {
    if (typeof adapter?.name !== 'string' || adapter.name.toLowerCase() !== normalizedCategory) {
      return children;
    }

    const adapterLocation =
      typeof adapter.adapterLocation === 'string' ? adapter.adapterLocation : '';
    if (!adapterLocation.trim()) {
      return children;
    }

    children.push({
      id: adapterLocation,
      icon: <RemoveIcon />,
      href: `/management/adapter?adapter=${encodeURIComponent(adapterLocation)}`,
      title: `Management - ${adapterLocation}`,
      link: true,
      show: true,
    });

    return children;
  }, []);
};

const buildLifecycleIcon = (adapterName, href, currentPath) => {
  const normalizedName = adapterName?.toLowerCase();
  const image = normalizedName
    ? `/static/img/${normalizedName}-light.svg`
    : '/static/img/meshery-logo/meshery-logo.png';

  return (
    <img
      src={image}
      style={{
        filter: isRouteActive(currentPath, href) ? activeIconFilter : '',
        width: '20px',
      }}
    />
  );
};

const resolveNavigatorComponents = ({
  providerUiAccessControl,
  theme,
  meshAdapters,
  catalogVisibility,
  currentPath,
}) => {
  const designPersistenceEnabled = Boolean(
    providerUiAccessControl?.providerCapabilities?.some(
      (capability) => capability.feature === 'persist-meshery-patterns',
    ),
  );

  return getNavigatorComponents(providerUiAccessControl, theme).map((category) => {
    if (category.id === LIFECYCLE) {
      return {
        ...category,
        children: category.children?.map((child) => {
          if (child.id === SERVICE_MESH) {
            return child;
          }

          return {
            ...child,
            icon: child.icon ?? buildLifecycleIcon(child.id, child.href, currentPath),
            children: buildAdapterChildren(meshAdapters, child.id),
          };
        }),
      };
    }

    if (category.id === CONFIGURATION) {
      const children = category.children?.map((child) => {
        if (child.id === DESIGN) {
          return {
            ...child,
            show: child.show !== false && designPersistenceEnabled,
          };
        }

        if (child.id === CATALOG) {
          return {
            ...child,
            show: catalogVisibility,
          };
        }

        return child;
      });

      return {
        ...category,
        children,
      };
    }

    return category;
  });
};

const NavigatorContent = () => {
  const { isDrawerCollapsed } = useSelector((state) => state.ui);
  const { meshAdapters } = useSelector((state) => state.adapter);
  const dispatch = useDispatch();
  const { catalogVisibility } = useSelector((state) => state.ui);
  const theme = useTheme();
  const router = useRouter();
  const currentPath = useMemo(() => router.asPath || '/', [router.asPath]);
  const [navigatorExtensions, setNavigatorExtensions] = useState(() =>
    ExtensionPointSchemaValidator('navigator')(),
  );
  const [showHelperButton, setShowHelperButton] = useState(false);
  const [openItems, setOpenItems] = useState<string[]>([]);
  const [hoveredId, setHoveredId] = useState<string | null>(null);
  const [providerUiAccessControl, setProviderUiAccessControl] =
    useState<ProviderUiAccessControl | null>(null);
  const [versionDetail, setVersionDetail] = useState(defaultVersionDetail);
  const { pinnedItemIds, togglePin, isPinned } = usePinnedNavItems();
  const mainNavItemRefs = useRef<Map<string, HTMLElement>>(new Map());
  const mainNavPinRefs = useRef<Map<string, HTMLButtonElement>>(new Map());
  const navigatorComponents = useMemo(() => {
    if (!providerUiAccessControl) {
      return [];
    }

    return resolveNavigatorComponents({
      providerUiAccessControl,
      theme,
      meshAdapters,
      catalogVisibility,
      currentPath,
    });
  }, [providerUiAccessControl, catalogVisibility, currentPath, meshAdapters, theme]);

  const leafItems = useMemo(
    () => getLeafNavigatorItems(navigatorComponents),
    [navigatorComponents],
  );

  const leafItemsById = useMemo(() => {
    const map = new Map();
    for (const item of leafItems) {
      map.set(item.id, item);
    }
    return map;
  }, [leafItems]);

  const resolvedPinnedItems = useMemo(() => {
    const resolved = [];
    for (const id of pinnedItemIds) {
      const item = leafItemsById.get(id);
      if (item) {
        resolved.push(item);
      }
    }
    return resolved;
  }, [pinnedItemIds, leafItemsById]);

  const parentIdByItemId = useMemo(
    () => buildParentIdMap(navigatorComponents),
    [navigatorComponents],
  );
  const restoreFocusAfterLastRemoved = (removedId: string) =>
    restoreFocusToMainNav({
      removedId,
      parentIdByItemId,
      openItems,
      itemRefs: mainNavItemRefs.current,
      pinRefs: mainNavPinRefs.current,
    });

  const isMobile = useMediaQuery(theme.breakpoints.down('sm'));

  const ExternalLinkIcon = (
    <IconExternalLink
      {...externalLinkIconStyle}
      transform="shrink-7"
      fill={theme.palette.icon.default}
    />
  );

  const externlinks = [
    {
      id: 'doc',
      href: 'https://docs.meshery.io',
      title: 'Documentation',
      icon: <FileIcon height="20px" width="20px" />,
      hovericon: (
        <FileIcon fill={theme.palette.background.brand.default} height="20px" width="20px" />
      ),
      external_icon: ExternalLinkIcon,
    },
    {
      id: 'community',
      href: 'https://slack.meshery.io',
      title: 'Community',
      icon: (
        <SlackIcon
          primaryColor="currentColor"
          secondaryColor="currentColor"
          tertiaryColor="currentColor"
          quaternaryColor="currentColor"
          height={20}
          width={20}
        />
      ),
      hovericon: <SlackIcon height={20} width={20} />,
      external_icon: ExternalLinkIcon,
    },
    {
      id: 'forum',
      href: 'https://discuss.meshery.io',
      title: 'Discussion Forum',
      icon: <DiscussForumIcon fill="currentColor" height="28px" width="28px" />,
      hovericon: <DiscussForumIcon height="28px" width="28px" />,
      external_icon: ExternalLinkIcon,
    },
    {
      id: 'issues',
      href: 'https://github.com/meshery/meshery/issues/new/choose',
      title: 'Issues',
      icon: <GithubIcon />,
      hovericon: <GithubIcon orgIcon />,
      external_icon: ExternalLinkIcon,
    },
  ];

  async function fetchCapabilities() {
    const { data: result, isSuccess, isError, error } = await getProviderCapabilities();

    if (isSuccess) {
      setNavigatorExtensions(
        ExtensionPointSchemaValidator('navigator')(result?.extensions?.navigator),
      );
      setProviderUiAccessControl(new ProviderUiAccessControl(result));
      dispatch(updateProviderCapabilities({ providerCapabilities: result }));
    }
    if (isError) {
      console.error('Error fetching capabilities', error);
    }
  }

  async function fetchVersionDetails() {
    const { data: result, isSuccess, isError, error } = await getSystemVersion();

    if (isSuccess) {
      setVersionDetail(
        result || {
          ...defaultVersionDetail,
          build: 'Unknown',
          latest: 'Unknown',
          commitsha: 'Unknown',
        },
      );
    }
    if (isError) {
      console.error('Error fetching version details', error);
    }
  }

  useEffect(() => {
    void Promise.all([fetchCapabilities(), fetchVersionDetails()]);
  }, []);

  useEffect(() => {
    const activeNavigatorItem = findNavigatorItemByPath(navigatorComponents, currentPath);

    if (!activeNavigatorItem) {
      return;
    }

    dispatch(updateTitle({ title: activeNavigatorItem.title }));
    dispatch(updateBetaBadge({ isBeta: activeNavigatorItem.isBeta }));
  }, [currentPath, dispatch, navigatorComponents]);

  useEffect(() => {
    if (isMobile && !isDrawerCollapsed) {
      dispatch(toggleDrawer({ isDrawerCollapsed: true }));
    }
    // This effect depends explicitely at the state of isMobile,
    // it closes the sidebar on mount when isMobile too
  }, [isMobile]);

  useEffect(() => {
    if (!isMobile || isDrawerCollapsed) return;

    const handleRouteChange = () => {
      dispatch(toggleDrawer({ isDrawerCollapsed: true }));
    };

    router.events?.on('routeChangeStart', handleRouteChange);

    return () => {
      router.events?.off('routeChangeStart', handleRouteChange);
    };
  }, [router.events, dispatch, isMobile, isDrawerCollapsed]);

  const handleTitleClick = () => {
    router.push('/');
  };

  const handleAdapterClick = (id, link) => {
    dispatch(setAdapter({ selectedAdapter: id }));
    if (id != -1 && !link) {
      router.push('/management');
    }
  };

  const toggleMiniDrawer = () => {
    dispatch(toggleDrawer({ isDrawerCollapsed: !isDrawerCollapsed }));
  };

  const toggleSpacing = () => {
    setShowHelperButton((previousValue) => !previousValue);
  };

  const toggleItemCollapse = (itemId) => {
    setOpenItems((activeItems) =>
      activeItems.includes(itemId)
        ? activeItems.filter((activeItem) => activeItem !== itemId)
        : [itemId],
    );
  };

  const getMesheryVersionText = () => {
    const { build, outdated, release_channel } = versionDetail;

    if (release_channel === 'edge' && outdated) return `${build}`;
    if (release_channel === 'edge' && !outdated) return `${release_channel}-latest`;
    if (release_channel === 'stable') return `${release_channel}-${build}`;

    return `${build}`;
  };
  const handleClickOutside = () => {
    if (isMobile && !isDrawerCollapsed) {
      dispatch(toggleDrawer({ isDrawerCollapsed: true }));
    }
  };

  const versionUpdateMsg = () => {
    const { outdated, latest } = versionDetail;

    if (outdated)
      return (
        <span style={{ marginLeft: '15px' }}>
          {'Update available '}
          <a
            href={`https://docs.meshery.io/project/releases/${latest}`}
            target="_blank"
            rel="noreferrer"
            style={{ color: 'white' }}
          >
            <CustomTextTooltip
              title={`Newer version of Meshery available: ${latest}`}
              placement="right"
            >
              <OpenInNewIcon
                fill={theme.palette.background.constant.white}
                style={{ width: '0.85rem', verticalAlign: 'middle' }}
              />
            </CustomTextTooltip>
          </a>
        </span>
      );

    return <span style={{ marginLeft: '15px' }}>Running latest</span>;
  };

  const openReleaseNotesInNew = () => {
    const { release_channel, build } = versionDetail;

    if (release_channel === 'edge')
      return (
        <a
          href="https://docs.meshery.io/project/releases"
          target="_blank"
          rel="noreferrer"
          style={{ color: 'white' }}
        >
          <OpenInNewIcon
            fill={theme.palette.background.constant.white}
            style={{ width: '0.85rem', verticalAlign: 'middle' }}
          />
        </a>
      );

    return (
      <a
        href={`https://docs.meshery.io/project/releases/${build}`}
        target="_blank"
        rel="noreferrer"
        style={{ color: 'white' }}
      >
        <OpenInNewIcon
          fill={theme.palette.background.constant.white}
          style={{ width: '0.85rem', verticalAlign: 'middle' }}
        />
      </a>
    );
  };

  const renderNavigatorExtensions = (children, depth) => {
    if (!children || children.length === 0) {
      return null;
    }

    // Extension point: see https://docs.meshery.io/reference/extensibility
    // for how you can add your own extension.
    const extensionItems = children
      .map(({ id, icon, href, title, children: subItems, show: showc }) => {
        if (typeof showc !== 'undefined' && !showc) {
          return null;
        }

        const isActive = isRouteActive(currentPath, href);
        const childExtensions = renderNavigatorExtensions(subItems, depth + 1);

        return (
          <RootDiv key={id} data-testid={depth === 1 ? 'extension-nav-root-item' : undefined}>
            <NavigatorListItem
              button
              depth={depth}
              isDrawerCollapsed={isDrawerCollapsed}
              isActive={isActive}
            >
              {extensionPointContent(icon, href, title, isDrawerCollapsed)}
            </NavigatorListItem>
            {childExtensions}
          </RootDiv>
        );
      })
      .filter(Boolean);

    if (extensionItems.length === 0) {
      return null;
    }

    if (depth === 1) {
      return extensionItems;
    }

    return (
      <NavigatorList disablePadding data-testid="extension-nav-submenu">
        {extensionItems}
      </NavigatorList>
    );
  };

  const extensionPointContent = (icon, href, name, drawerCollapsed) => {
    let content = (
      <>
        <NavigatorLink data-testid={name}>
          <CustomTooltip
            title={name}
            placement="right"
            disableFocusListener={!drawerCollapsed}
            disableTouchListener={!drawerCollapsed}
            disableHoverListener={!drawerCollapsed}
          >
            <MainListIcon>
              <img
                src={icon}
                alt={`${name} icon`}
                style={{
                  width: '20px',
                  filter: isRouteActive(currentPath, href) ? activeIconFilter : '',
                }}
              />
            </MainListIcon>
          </CustomTooltip>
          <SideBarText drawerCollapsed={drawerCollapsed}>{name}</SideBarText>
        </NavigatorLink>
      </>
    );

    if (href) {
      content = (
        <Link
          href={href}
          onClick={() => dispatch(updateExtensionType({ extensionType: 'navigator' }))}
        >
          <Box>{content}</Box>
        </Link>
      );
    }

    return content;
  };

  const renderChildren = (idname, children, depth) => {
    if (!children?.length) {
      return null;
    }

    const isLifecycleGroup = idname === LIFECYCLE;
    const ListItemComponent = isLifecycleGroup ? NavigatorListItemIII : NavigatorListItemII;

    return (
      <List disablePadding>
        {children.map(
          ({
            id: idc,
            title: titlec,
            icon: iconc,
            href: hrefc,
            show: showc,
            link: linkc,
            children: childrenc,
            permissionKey: permissionc,
          }) => {
            if (typeof showc !== 'undefined' && !showc) {
              return null;
            }

            const isActive = isRouteActive(currentPath, hrefc);
            const isPinnableChild =
              Boolean(linkc) &&
              Boolean(hrefc) &&
              (!childrenc || childrenc.length === 0) &&
              showc !== false;

            return (
              <NavRowWrapper
                key={idc}
                show={showc}
                data-nav-row-wrapper
                data-testid={`nav-row-${idc}`}
              >
                <ListItemComponent
                  ref={setElementMapRef(mainNavItemRefs, idc)}
                  {...(isLifecycleGroup
                    ? {
                        component: 'a',
                        isShow: !showc,
                      }
                    : {})}
                  button
                  data-testid={idc}
                  depth={depth}
                  isDrawerCollapsed={isDrawerCollapsed}
                  isActive={isActive}
                  onClick={() => {
                    if (isLifecycleGroup) {
                      handleAdapterClick(idc, linkc);
                    }

                    if (linkc && hrefc) {
                      router.push(hrefc);
                    }
                  }}
                  permissionKey={permissionc}
                  permissionAction="showShield"
                >
                  {linkContent(iconc, titlec, hrefc, false, isDrawerCollapsed)}
                </ListItemComponent>
                {!isDrawerCollapsed && isPinnableChild && (
                  <PinToggleButton
                    ref={setElementMapRef(mainNavPinRefs, idc)}
                    id={idc}
                    title={titlec}
                    pinned={isPinned(idc)}
                    onToggle={togglePin}
                  />
                )}
                {renderChildren(idname, childrenc, depth + 1)}
              </NavRowWrapper>
            );
          },
        )}
      </List>
    );
  };

  const linkContent = (iconc, titlec, hrefc, linkc, drawerCollapsed) => {
    const updatedIcon =
      React.isValidElement(iconc) && typeof iconc.type !== 'string'
        ? React.cloneElement(iconc, {
            fill: isRouteActive(currentPath, hrefc)
              ? theme.palette.icon.brand
              : theme.palette.common.white,
          })
        : iconc;
    let linkContent = (
      <>
        <LinkContainer>
          <CustomTooltip
            title={titlec}
            placement="right"
            disableFocusListener={!drawerCollapsed}
            disableHoverListener={!drawerCollapsed}
            disableTouchListener={!drawerCollapsed}
          >
            <MainListIcon>{updatedIcon}</MainListIcon>
          </CustomTooltip>
          <SideBarText drawerCollapsed={drawerCollapsed}>{titlec}</SideBarText>
        </LinkContainer>
      </>
    );

    if (linkc && hrefc) {
      linkContent = <Link href={hrefc}>{linkContent}</Link>;
    }
    return linkContent;
  };

  const Title = (
    <div
      style={
        !providerUiAccessControl?.isNavigatorComponentEnabled([DASHBOARD]) ? cursorNotAllowed : {}
      }
    >
      <>
        <StyledListItem
          component="a"
          onClick={handleTitleClick}
          disableLogo={!providerUiAccessControl?.isNavigatorComponentEnabled([DASHBOARD])}
        >
          {isDrawerCollapsed ? (
            <>
              <MainLogoCollapsed
                src="/static/img/meshery-logo/meshery-logo.png"
                onClick={handleTitleClick}
              />
              <MainLogoTextCollapsed
                src="/static/img/meshery-logo/meshery-logo-text.png"
                onClick={handleTitleClick}
              />
            </>
          ) : (
            <>
              <MainLogo
                src="/static/img/meshery-logo/meshery-logo.png"
                onClick={handleTitleClick}
              />
              <MainLogoText
                src="/static/img/meshery-logo/meshery-logo-text.png"
                onClick={handleTitleClick}
              />
            </>
          )}
        </StyledListItem>
      </>
    </div>
  );

  const Menu = (
    <>
      <HideScrollbar disablePadding>
        {providerUiAccessControl && (
          <NavigatorFavorites
            resolvedPinnedItems={resolvedPinnedItems}
            isDrawerCollapsed={isDrawerCollapsed}
            hoveredId={hoveredId}
            setHoveredId={setHoveredId}
            currentPath={currentPath}
            onTogglePin={togglePin}
            onRestoreFocusAfterLastRemoved={restoreFocusAfterLastRemoved}
          />
        )}
        {navigatorComponents.map(
          ({
            id: childId,
            title,
            icon,
            href,
            show,
            link,
            children,
            hovericon,
            submenu,
            permissionKey,
          }) => {
            const hasChildren = Array.isArray(children) && children.length > 0;
            const isPinnable = !hasChildren && Boolean(link) && Boolean(href) && show !== false;
            return (
              <NavRowWrapper
                key={childId}
                show={show}
                data-nav-row-wrapper
                data-testid={`nav-row-${childId}`}
              >
                <SideBarListItem
                  ref={setElementMapRef(mainNavItemRefs, childId)}
                  dense
                  key={childId}
                  link={!!link}
                  isActive={isRouteActive(currentPath, href)}
                  isShow={!show}
                  onClick={() => {
                    // Leaf items navigate via their link; there is nothing to expand/collapse,
                    // so never add them to openItems (doing so would strand them there and break
                    // the submenu-aware onMouseLeave below).
                    if (!hasChildren) return;
                    // Keep an already-open link submenu open when its row is clicked again.
                    if (link && openItems.includes(childId)) return;
                    toggleItemCollapse(childId);
                  }}
                  onMouseOver={() => (isDrawerCollapsed ? setHoveredId(childId) : null)}
                  onMouseLeave={() =>
                    !submenu || !openItems.includes(childId) ? setHoveredId(null) : null
                  }
                  permissionKey={permissionKey}
                  permissionAction="showShield"
                  {...(link && href ? { component: Link, href } : {})}
                >
                  <NavigatorLink data-testid={childId}>
                    <CustomTooltip
                      title={childId}
                      placement="right"
                      disableFocusListener={!isDrawerCollapsed}
                      disableHoverListener={true}
                      disableTouchListener={!isDrawerCollapsed}
                      TransitionComponent={Zoom}
                    >
                      {isDrawerCollapsed &&
                      (hoveredId === childId || (openItems.includes(childId) && submenu)) ? (
                        <div>
                          <CustomTooltip title={title} placement="right" TransitionComponent={Zoom}>
                            <ListItemIcon style={{ marginLeft: '20%', marginBottom: '0.4rem' }}>
                              {hovericon ?? icon}
                            </ListItemIcon>
                          </CustomTooltip>
                        </div>
                      ) : (
                        <MainListIcon>{icon}</MainListIcon>
                      )}
                    </CustomTooltip>
                    <SideBarText drawerCollapsed={isDrawerCollapsed}>{title}</SideBarText>
                  </NavigatorLink>
                  {hasChildren && (
                    <ExpandMore
                      onClick={(e) => {
                        e.preventDefault();
                        e.stopPropagation();
                        toggleItemCollapse(childId);
                      }}
                      isExpanded={openItems.includes(childId)}
                      theme={theme}
                      hasChildren={hasChildren}
                      isDrawerCollapsed={isDrawerCollapsed}
                    />
                  )}
                </SideBarListItem>
                {!isDrawerCollapsed && isPinnable && (
                  <PinToggleButton
                    ref={setElementMapRef(mainNavPinRefs, childId)}
                    id={childId}
                    title={title}
                    pinned={isPinned(childId)}
                    onToggle={togglePin}
                  />
                )}
                <Collapse
                  in={openItems.includes(childId)}
                  style={{
                    backgroundColor: theme.palette.navigation.secondary,
                    opacity: '100%',
                  }}
                >
                  {renderChildren(childId, children, 1)}
                </Collapse>
              </NavRowWrapper>
            );
          },
        )}
        {navigatorExtensions.length ? (
          <Box component="div" data-testid="extension-navigation-region">
            <SecondaryDivider />
            {renderNavigatorExtensions(navigatorExtensions, 1)}
          </Box>
        ) : null}
        <SecondaryDivider />
      </HideScrollbar>
    </>
  );

  const [hoveredHelpIcon, setHoveredHelpIcon] = React.useState<string | null>(null);

  const HelpIcons = (
    <>
      <NavigatorHelpIcons
        isCollapsed={isDrawerCollapsed}
        isHelperOpen={showHelperButton}
        size="large"
        orientation={isDrawerCollapsed ? 'vertical' : 'horizontal'}
      >
        {externlinks.map(({ id, icon, hovericon, title, href }, index) => {
          const isHovered = hoveredHelpIcon === id;
          return (
            <HelpListItem
              key={id}
              style={isDrawerCollapsed && !showHelperButton ? { display: 'none' } : {}}
              onMouseEnter={() => setHoveredHelpIcon(id)}
              onMouseLeave={() => setHoveredHelpIcon(null)}
            >
              <Grow
                in={showHelperButton || !isDrawerCollapsed}
                timeout={{ enter: 600 - index * 200, exit: 100 * index }}
              >
                <a
                  href={href}
                  target="_blank"
                  rel="noreferrer"
                  style={
                    isDrawerCollapsed
                      ? { display: 'flex', alignItems: 'center', justifyContent: 'center' }
                      : {}
                  }
                >
                  <CustomTextTooltip title={title} placement={isDrawerCollapsed ? 'right' : 'top'}>
                    <ListIconSide>{isHovered && hovericon ? hovericon : icon}</ListIconSide>
                  </CustomTextTooltip>
                </a>
              </Grow>
            </HelpListItem>
          );
        })}
        <HelpListItem key="help-button" style={{ display: isDrawerCollapsed ? 'flex' : 'none' }}>
          <CustomTextTooltip title="Help" placement={isDrawerCollapsed ? 'right' : 'top'}>
            <HelpButton isCollapsed={isDrawerCollapsed} onClick={toggleSpacing}>
              <HelpOutlinedIcon
                style={{
                  fontSize: '1.45rem',
                  ...iconSmall,
                  color: theme.palette.background.constant.white,
                  opacity: '0.7',
                  transition: 'opacity 200ms linear',
                  '&:hover': {
                    opacity: 1,
                    background: 'transparent',
                  },
                  '&:focus': {
                    opacity: 1,
                    background: 'transparent',
                  },
                }}
              />
            </HelpButton>
          </CustomTextTooltip>
        </HelpListItem>
      </NavigatorHelpIcons>
    </>
  );

  const Version = (
    <ListItem
      style={{
        position: 'sticky',
        paddingLeft: 0,
        paddingRight: 0,
        color: theme.palette.background.constant.white,
        fontSize: '0.75rem',
      }}
    >
      {isDrawerCollapsed ? (
        <div style={{ textAlign: 'center', width: '100%' }}>{versionDetail.build}</div>
      ) : (
        <Grow
          in={!isDrawerCollapsed}
          timeout={{ enter: 800, exit: 100 }}
          style={{ textAlign: 'center', width: '100%' }}
        >
          <span>
            {getMesheryVersionText()} {'  '}
            <span style={{ cursor: 'pointer' }}>{openReleaseNotesInNew()}</span>
            {versionUpdateMsg()}
          </span>
        </Grow>
      )}
    </ListItem>
  );

  const isTogglerEnabled = providerUiAccessControl?.isNavigatorComponentEnabled?.([TOGGLER]);

  const Chevron = (
    <ChevronButtonWrapper
      type="button"
      isCollapsed={isDrawerCollapsed}
      onClick={isTogglerEnabled ? toggleMiniDrawer : undefined}
      aria-label="Toggle sidebar navigation"
      aria-expanded={!isDrawerCollapsed}
      style={isTogglerEnabled ? {} : cursorNotAllowed}
      disabled={!isTogglerEnabled}
    >
      <div style={isTogglerEnabled ? {} : disabledStyle}>
        <LeftArrowIcon
          aria-hidden="true"
          style={{
            cursor: 'pointer',
            verticalAlign: 'middle',
          }}
          fill={theme.palette.icon.default}
          stroke={theme.palette.icon.default}
          width="1.2rem"
          height="2.8rem"
        />
      </div>
    </ChevronButtonWrapper>
  );

  return (
    <NoSsr>
      <ClickAwayListener
        onClickAway={handleClickOutside}
        mouseEvent={isMobile ? 'onMouseDown' : false}
        touchEvent={isMobile ? 'onTouchStart' : false}
      >
        <SidebarDrawer isCollapsed={isDrawerCollapsed} variant="permanent">
          {Title}
          {Menu}
          <FixedSidebarFooter>
            <MinimizedConsoles isDrawerCollapsed={isDrawerCollapsed} />
            {Chevron}
            {HelpIcons}
            {Version}
          </FixedSidebarFooter>
        </SidebarDrawer>
      </ClickAwayListener>
    </NoSsr>
  );
};

export const Navigator = NavigatorContent;

export default Navigator;
