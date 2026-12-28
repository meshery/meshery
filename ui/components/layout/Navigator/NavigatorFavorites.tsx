import React, { useEffect, useRef } from 'react';
import Link from 'next/link';
import {
  CustomTooltip,
  ListItemIcon,
  OutlinedPinIcon,
  styled,
  useTheme,
  Zoom,
} from '@sistent/sistent';
import {
  MainListIcon,
  NavigatorLink,
  SecondaryDivider,
  SideBarListItem,
  SideBarText,
} from '../../general/style';
import PinToggleButton, { NavRowWrapper } from './PinToggleButton';
import { isRouteActive } from './routeMatching';

const isElementFocusableVisible = (el: HTMLElement | null | undefined): el is HTMLElement => {
  if (!el || !el.isConnected) return false;
  if ((el as HTMLButtonElement).disabled || el.getAttribute('aria-disabled') === 'true') {
    return false;
  }

  let current: HTMLElement | null = el;
  while (current) {
    if (
      current.hasAttribute('hidden') ||
      current.hasAttribute('inert') ||
      current.getAttribute('aria-hidden') === 'true'
    ) {
      return false;
    }
    if (current.style.display === 'none' || current.style.visibility === 'hidden') {
      return false;
    }
    const computed = window.getComputedStyle(current);
    if (computed.display === 'none' || computed.visibility === 'hidden') {
      return false;
    }
    current = current.parentElement;
  }

  return window.getComputedStyle(el).pointerEvents !== 'none';
};

export const focusElementIfVisible = (el: HTMLElement | null | undefined): boolean => {
  if (!isElementFocusableVisible(el)) return false;
  el.focus();
  return document.activeElement === el;
};

export const setElementMapRef =
  <T extends HTMLElement>(mapRef: React.MutableRefObject<Map<string, T>>, key: string) =>
  (el: T | null) => {
    if (el) {
      mapRef.current.set(key, el);
    } else {
      mapRef.current.delete(key);
    }
  };

export const buildParentIdMap = (items: NavigatorItem[]): Map<string, string> => {
  const map = new Map<string, string>();
  const traverse = (list: NavigatorItem[], parentId?: string) => {
    for (const item of list) {
      if (parentId) {
        map.set(item.id, parentId);
      }
      if (Array.isArray(item.children) && item.children.length > 0) {
        traverse(item.children, item.id);
      }
    }
  };
  traverse(items);
  return map;
};

export const restoreFocusToMainNav = ({
  removedId,
  parentIdByItemId,
  openItems,
  itemRefs,
  pinRefs,
}: {
  removedId: string;
  parentIdByItemId: Map<string, string>;
  openItems: string[];
  itemRefs: Map<string, HTMLElement>;
  pinRefs: Map<string, HTMLButtonElement>;
}) => {
  const ancestors: string[] = [];
  let parentId = parentIdByItemId.get(removedId);
  while (parentId) {
    ancestors.push(parentId);
    parentId = parentIdByItemId.get(parentId);
  }

  const rootCategory = ancestors[ancestors.length - 1];
  if (rootCategory && !openItems.includes(rootCategory)) {
    focusElementIfVisible(itemRefs.get(rootCategory));
    return;
  }

  if (focusElementIfVisible(pinRefs.get(removedId))) return;
  if (focusElementIfVisible(itemRefs.get(removedId))) return;
  for (const ancestorId of ancestors) {
    if (focusElementIfVisible(itemRefs.get(ancestorId))) return;
  }
};

interface PendingFocusRestore {
  removedId: string;
  removedRowEl: HTMLElement | null;
  candidateIds: string[];
}

const FavoritesHeader = styled('div')(({ theme }) => ({
  padding: '8px 24px 4px 24px',
  fontSize: '0.75rem',
  fontWeight: 600,
  textTransform: 'uppercase',
  letterSpacing: '0.08em',
  color: theme.palette.background.constant.white,
  opacity: 0.6,
  userSelect: 'none',
}));

const FavoritesEmptyCollapsed = styled('div')(({ theme }) => ({
  display: 'flex',
  alignItems: 'center',
  justifyContent: 'center',
  height: 36,
  color: theme.palette.background.constant.white,
  opacity: 0.35,
}));

const FavoritesEmptyExpanded = styled('div')(({ theme }) => ({
  padding: '8px 24px',
  fontSize: '0.8125rem',
  color: theme.palette.background.constant.white,
  opacity: 0.5,
  fontStyle: 'italic',
}));

const CollapsedFavListItemIcon = styled(ListItemIcon)(() => ({
  marginLeft: '20%',
  marginBottom: '0.4rem',
}));

export interface NavigatorItem {
  id: string;
  title: string;
  icon?: React.ReactNode;
  hovericon?: React.ReactNode;
  href?: string;
  link?: boolean;
  show?: boolean;
  permissionKey?: string;
  [key: string]: any;
}

export interface NavigatorFavoritesProps {
  resolvedPinnedItems: NavigatorItem[];
  isDrawerCollapsed: boolean;
  hoveredId: string | null;
  setHoveredId: (id: string | null) => void;
  currentPath: string;
  onTogglePin: (id: string) => void;
  onRestoreFocusAfterLastRemoved?: (removedId: string) => void;
}

export const NavigatorFavorites: React.FC<NavigatorFavoritesProps> = ({
  resolvedPinnedItems,
  isDrawerCollapsed,
  hoveredId,
  setHoveredId,
  currentPath,
  onTogglePin,
  onRestoreFocusAfterLastRemoved,
}) => {
  const theme = useTheme();
  const rowRefs = useRef<Map<string, HTMLDivElement>>(new Map());
  const unpinButtonRefs = useRef<Map<string, HTMLButtonElement>>(new Map());
  const pendingFocusRestoreRef = useRef<PendingFocusRestore | null>(null);

  const handleUnpin = (id: string) => {
    const rowEl = rowRefs.current.get(id) ?? null;
    if (rowEl && rowEl.contains(document.activeElement)) {
      const removedIndex = resolvedPinnedItems.findIndex((item) => item.id === id);
      const nextIds = resolvedPinnedItems.slice(removedIndex + 1).map((item) => item.id);
      const prevIds = resolvedPinnedItems
        .slice(0, removedIndex)
        .map((item) => item.id)
        .reverse();
      pendingFocusRestoreRef.current = {
        removedId: id,
        removedRowEl: rowEl,
        candidateIds: [...nextIds, ...prevIds],
      };
    }

    onTogglePin(id);
  };

  useEffect(() => {
    const pending = pendingFocusRestoreRef.current;
    if (!pending) return;
    if (resolvedPinnedItems.some((item) => item.id === pending.removedId)) return;

    pendingFocusRestoreRef.current = null;
    const active = document.activeElement;
    const canRestore =
      !active ||
      active === document.body ||
      active === document.documentElement ||
      Boolean(pending.removedRowEl?.contains(active));
    if (!canRestore) return;

    for (const candidateId of pending.candidateIds) {
      if (focusElementIfVisible(unpinButtonRefs.current.get(candidateId))) {
        return;
      }
    }

    onRestoreFocusAfterLastRemoved?.(pending.removedId);
  }, [resolvedPinnedItems, onRestoreFocusAfterLastRemoved]);

  return (
    <div data-testid="favorites-section">
      {!isDrawerCollapsed && (
        <FavoritesHeader data-testid="favorites-header">Favorites</FavoritesHeader>
      )}
      {resolvedPinnedItems.length === 0 ? (
        isDrawerCollapsed ? (
          <CustomTooltip title="No pinned favorites" placement="right" TransitionComponent={Zoom}>
            <FavoritesEmptyCollapsed data-testid="favorites-empty-state-collapsed">
              <OutlinedPinIcon
                width="16px"
                height="16px"
                fill="currentColor"
                aria-hidden="true"
                focusable="false"
              />
            </FavoritesEmptyCollapsed>
          </CustomTooltip>
        ) : (
          <FavoritesEmptyExpanded data-testid="favorites-empty-state">
            No pinned favorites
          </FavoritesEmptyExpanded>
        )
      ) : (
        resolvedPinnedItems.map((item) => {
          const isActive = isRouteActive(currentPath, item.href);
          const updatedFavIcon =
            React.isValidElement(item.icon) && typeof item.icon.type !== 'string'
              ? React.cloneElement(item.icon as React.ReactElement<any>, {
                  fill: isActive ? theme.palette.icon.brand : theme.palette.common.white,
                })
              : item.icon;

          return (
            <NavRowWrapper
              key={`favorite-${item.id}`}
              ref={setElementMapRef(rowRefs, item.id)}
              show={item.show}
              data-nav-row-wrapper
              data-testid={`favorites-row-${item.id}`}
            >
              <CustomTooltip
                title={item.title}
                placement="right"
                disableFocusListener={!isDrawerCollapsed}
                disableHoverListener={!isDrawerCollapsed}
                disableTouchListener={!isDrawerCollapsed}
                slots={{ transition: Zoom }}
              >
                <SideBarListItem
                  dense
                  link={true}
                  isActive={isActive}
                  aria-label={item.title}
                  onMouseOver={() => (isDrawerCollapsed ? setHoveredId(`fav-${item.id}`) : null)}
                  onMouseLeave={() => (isDrawerCollapsed ? setHoveredId(null) : null)}
                  permissionKey={item.permissionKey}
                  permissionAction="showShield"
                  {...(item.href ? { component: Link, href: item.href } : {})}
                >
                  <NavigatorLink data-testid={`favorite-${item.id}`}>
                    {isDrawerCollapsed && hoveredId === `fav-${item.id}` ? (
                      <CollapsedFavListItemIcon>
                        {item.hovericon ?? item.icon}
                      </CollapsedFavListItemIcon>
                    ) : (
                      <MainListIcon>{updatedFavIcon}</MainListIcon>
                    )}
                    <SideBarText drawerCollapsed={isDrawerCollapsed}>{item.title}</SideBarText>
                  </NavigatorLink>
                </SideBarListItem>
              </CustomTooltip>
              {!isDrawerCollapsed && (
                <PinToggleButton
                  ref={setElementMapRef(unpinButtonRefs, item.id)}
                  id={item.id}
                  title={item.title}
                  pinned={true}
                  onToggle={handleUnpin}
                  testId={`unpin-button-${item.id}`}
                />
              )}
            </NavRowWrapper>
          );
        })
      )}
      <SecondaryDivider />
    </div>
  );
};

export default NavigatorFavorites;
