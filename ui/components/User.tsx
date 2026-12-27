import React, { useState, useRef, useEffect } from 'react';
import { Avatar, Button, NoSsr } from '@sistent/sistent';
import Link from 'next/link';
import { useGetLoggedInUserQuery } from '@/rtk-query/user';
import ExtensionPointSchemaValidator from '../utils/ExtensionPointSchemaValidator';
import { useNotification } from '@/utils/hooks/useNotification';
import { EVENT_TYPES } from 'lib/event-types';
import { IconButtonAvatar } from './layout/Header/Header.styles';
import { useDispatch, useSelector } from 'react-redux';
import { updateUser } from '@/store/slices/mesheryUi';
/**
 * Extension Point: Avatar behavior for User Modes
 * Insert custom logic here to handle Single User mode, Anonymous User mode, Multi User mode behavior.
 */
const User = (props) => {
  const [userLoaded, setUserLoaded] = useState(false);
  const [account, setAccount] = useState([]);
  const capabilitiesLoadedRef = useRef(false);
  const loginStateRef = useRef(null);
  // Deduplicate error notifications across effect re-runs for the same error instance.
  const lastNotifiedErrorRef = useRef(null);
  const { notify } = useNotification();
  const dispatch = useDispatch();
  const { providerCapabilities } = useSelector((state) => state.ui);
  const {
    data: userData,
    isSuccess: isGetUserSuccess,
    isError: isGetUserError,
    error: getUserError,
  } = useGetLoggedInUserQuery();

  const getProfileUrl = () => {
    return (account || [])?.find((item) => item.title === 'Cloud Account')?.href;
  };

  const goToProfile = () => {
    const profileUrl = getProfileUrl();
    if (profileUrl) {
      window.open(profileUrl, '_blank', 'noopener,noreferrer');
      return;
    }
    notify({
      message: 'Please log in to access this profile',
      event_type: EVENT_TYPES.WARNING,
    });
  };

  useEffect(() => {
    if (!userLoaded && isGetUserSuccess) {
      lastNotifiedErrorRef.current = null;
      // userData is normalized by getLoggedInUser's transformResponse
      // (userId backfilled from id for the v1beta3 Cloud response).
      dispatch(updateUser({ user: userData }));
      setUserLoaded(true);
    } else if (isGetUserError && lastNotifiedErrorRef.current !== getUserError) {
      lastNotifiedErrorRef.current = getUserError;
      notify({
        message: 'Error fetching user',
        event_type: EVENT_TYPES.ERROR,
        details: getUserError?.data,
      });
    }
  }, [dispatch, getUserError, isGetUserError, isGetUserSuccess, notify, userData, userLoaded]);

  useEffect(() => {
    if (!capabilitiesLoadedRef.current && providerCapabilities) {
      capabilitiesLoadedRef.current = true;
      setAccount(
        ExtensionPointSchemaValidator('account')(providerCapabilities?.extensions?.account),
      );
    }
  }, [providerCapabilities]);

  const { color } = props;

  // Relative ref keeps search and hash (including mode=design). An absolute
  // href is a same-origin URL the server used to reject, dropping the user
  // on /extension/meshmap with the query stripped.
  const refURL = btoa(
    `${window.location.pathname}${window.location.search}${window.location.hash}`,
  );

  if (userData?.status == 'anonymous') {
    // Bind this sign-in to the browser: mint a one-shot state nonce, carry
    // it in the callback URL, and write it to a short-lived cookie when
    // Sign In is activated. TokenHandler only redeems callbacks from a
    // browser holding this state. Writing the cookie on activation rather
    // than render keeps a merely-rendered page from holding a live state
    // an attacker-token link could ride. Mint once per mount so the link
    // and the cookie written on click always carry the same nonce.
    // Fail closed without crypto.getRandomValues (insecure context): no
    // state is minted, so the callback is rejected rather than bound to a
    // predictable Math.random nonce.
    if (!loginStateRef.current && window.crypto?.getRandomValues) {
      const stateBytes = new Uint8Array(24);
      window.crypto.getRandomValues(stateBytes);
      loginStateRef.current = btoa(String.fromCharCode(...stateBytes))
        .replace(/\+/g, '-')
        .replace(/\//g, '_')
        .replace(/=+$/, '');
    }
    const loginState = loginStateRef.current;
    const source = new URL('/api/user/token', window.location.origin);
    if (loginState) {
      source.searchParams.set('state', loginState);
    }
    const sourceURL = btoa(source.toString());
    // btoa emits standard base64, whose '+' decodes back to a space in a query
    // value. URLSearchParams percent-encodes every value, so the server reads
    // the ref and source it was sent.
    const params = new URLSearchParams({
      anonymousUserID: userData?.id ?? '',
      source: sourceURL,
      ref: refURL,
    });
    const url = `${providerCapabilities?.providerUrl}?${params.toString()}`;
    const persistLoginState = () => {
      if (!loginState) {
        return;
      }
      const secure = window.location.protocol === 'https:' ? '; Secure' : '';
      document.cookie = `meshery_login_state=${loginState}; path=/; max-age=600; SameSite=Lax${secure}`;
    };

    return (
      <Link href={url} onClick={persistLoginState} onAuxClick={persistLoginState}>
        <Button variant="contained" color="primary" data-testid="sign-in-button">
          Sign In
        </Button>
      </Link>
    );
  }

  return (
    <div>
      <NoSsr>
        <div data-testid="profile-button">
          <IconButtonAvatar color={color} aria-haspopup="true" onClick={goToProfile}>
            <Avatar
              sx={{ height: 36, width: 36 }}
              src={isGetUserSuccess ? userData?.avatarUrl : null}
              imgProps={{ referrerPolicy: 'no-referrer' }}
            />
          </IconButtonAvatar>
        </div>
      </NoSsr>
    </div>
  );
};

const UserProvider = (props) => {
  return <User {...props} />;
};

export default UserProvider;
