import React, { useState, useRef, useEffect } from 'react';
import { useRouter } from 'next/router';
import { useGetLoggedInUserQuery, useLazyGetTokenQuery } from '@/rtk-query/user';
import ExtensionPointSchemaValidator from '../../../utils/ExtensionPointSchemaValidator';
import { useNotification } from '@/utils/hooks/useNotification';
import { EVENT_TYPES } from 'lib/event-types';
import { Keys } from '@meshery/schemas/permissions';
import { MenuIcon, NavigationNavbar, Popover, useHasPermission } from '@sistent/sistent';
import { IconButtonMenu } from './Header.styles';
import { useDispatch, useSelector } from 'react-redux';
import { updateExtensionType, updateUser } from '@/store/slices/mesheryUi';
import { useRegistryModal } from '@/utils/hooks/useRegistryModal';

function exportToJsonFile(jsonData, filename) {
  let dataStr = JSON.stringify(jsonData);
  let dataUri = 'data:application/json;charset=utf-8,' + encodeURIComponent(dataStr);
  let linkElement = document.createElement('a');
  linkElement.setAttribute('href', dataUri);
  linkElement.setAttribute('download', filename);
  linkElement.click();
  linkElement.remove();
}

/**
 * Extension Point: Avatar behavior for User Modes
 * Insert custom logic here to handle Single User mode, Anonymous User mode, Multi User mode behavior.
 */
const HeaderMenu = () => {
  const hasDownloadTokenPermission = useHasPermission(Keys.SecurityManagementDownloadToken);
  const dispatch = useDispatch();
  const { providerCapabilities } = useSelector((state) => state.ui);
  const [userLoaded, setUserLoaded] = useState(false);
  const [account, setAccount] = useState([]);
  const capabilitiesLoadedRef = useRef(false);
  const lastNotifiedErrorRef = useRef(null);
  const { notify } = useNotification();
  const router = useRouter();
  const [anchorEl, setAnchorEl] = useState(null);
  const registryModal = useRegistryModal();

  const {
    data: userData,
    isSuccess: isGetUserSuccess,
    isError: isGetUserError,
    error: getUserError,
  } = useGetLoggedInUserQuery();

  const [triggerGetToken, { isError: isTokenError, error: tokenError }] = useLazyGetTokenQuery();

  const handleLogout = () => {
    window.location.href = '/user/logout';
    handleClose();
  };

  const handlePreference = () => {
    router.push('/user/preferences');
    handleClose();
  };

  const handleSettings = () => {
    router.push('/settings');
    handleClose();
  };
  const handleRegistry = () => {
    registryModal?.openModal();
    handleClose();
  };
  const handleConnections = () => {
    router.push('/management/connections');
    handleClose();
  };

  const handleGetToken = () => {
    triggerGetToken()
      .unwrap()
      .then((data) => {
        exportToJsonFile(data, 'auth.json');
        handleClose();
      });
  };

  useEffect(() => {
    if (!userLoaded && isGetUserSuccess) {
      lastNotifiedErrorRef.current = null;
      dispatch(updateUser({ user: userData }));
      setUserLoaded(true);
    } else if (isGetUserError) {
      if (lastNotifiedErrorRef.current !== getUserError) {
        lastNotifiedErrorRef.current = getUserError;
        notify({
          message: 'Error fetching user',
          event_type: EVENT_TYPES.ERROR,
          details: getUserError?.data,
        });
      }
    } else if (isGetUserSuccess) {
      lastNotifiedErrorRef.current = null;
    }
  }, [userData, isGetUserSuccess, isGetUserError, getUserError, userLoaded, dispatch, notify]);

  // Side-effect notifications belong in useEffect — calling notify during render
  // fires on every render and triggers infinite update loops.
  useEffect(() => {
    if (isTokenError) {
      notify({
        message: 'Error fetching token',
        event_type: EVENT_TYPES.ERROR,
        details: tokenError?.data,
      });
    }
  }, [isTokenError, tokenError, notify]);

  useEffect(() => {
    if (!capabilitiesLoadedRef.current && providerCapabilities) {
      capabilitiesLoadedRef.current = true;
      setAccount(
        ExtensionPointSchemaValidator('account')(providerCapabilities?.extensions?.account),
      );
    }
  }, [providerCapabilities]);

  const getAccountNavigationItems = () => {
    const accountItems = account.map((item) => ({
      id: item.id,
      title: item.title,
      onClick: () => {
        if (item.href) {
          dispatch(updateExtensionType({ extensionType: item.title }));
          router.push(item.href);
          handleClose();
        }
      },
      permission: typeof item.show === 'undefined' ? true : item.show,
    }));

    const defaultItems = [];

    // Only add Get Token if there are no account items
    if (!account.length) {
      defaultItems.push({
        id: 'get-token',
        title: 'Get Token',
        onClick: handleGetToken,
        permission: hasDownloadTokenPermission,
      });
    }

    // Always add these items
    defaultItems.push(
      {
        id: 'Connections',
        title: 'Connections',
        onClick: handleConnections,
        showOnWeb: false,
      },
      {
        id: 'settings',
        title: 'Settings',
        onClick: handleSettings,
      },
      {
        id: 'registry',
        title: 'Registry',
        onClick: handleRegistry,
        permission: true,
      },
      {
        id: 'preferences',
        title: 'Preferences',
        onClick: handlePreference,
        permission: true,
      },
      {
        id: 'logout',
        title: 'Logout',
        onClick: handleLogout,
        permission: true,
      },
    );

    return [...accountItems, ...defaultItems];
  };

  if (userData?.status === 'anonymous') {
    return null;
  }

  const handleClose = () => {
    setAnchorEl(null);
  };

  const handleClick = (event) => {
    setAnchorEl(event.currentTarget);
  };

  const open = Boolean(anchorEl);
  const id = open ? 'menu-popover' : undefined;

  return (
    <>
      <IconButtonMenu aria-describedby={id} onClick={handleClick}>
        <MenuIcon
          sx={{
            height: 28,
            width: 28,
          }}
        />
      </IconButtonMenu>

      <Popover
        id={id}
        open={open}
        anchorEl={anchorEl}
        onClose={handleClose}
        anchorOrigin={{
          vertical: 'bottom',
          horizontal: 'right',
        }}
        transformOrigin={{
          vertical: 'top',
          horizontal: 'right',
        }}
        style={{ marginTop: '1rem' }}
      >
        <NavigationNavbar
          navigationItems={getAccountNavigationItems()}
          ListItemTextProps={{
            primaryTypographyProps: {
              sx: {
                fontSize: '1rem',
              },
            },
          }}
        />
      </Popover>
    </>
  );
};

export default HeaderMenu;
