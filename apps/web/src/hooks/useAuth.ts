import { useAppDispatch, useAppSelector } from "#/redux/hooks";
import { updateAuthState } from "#/redux/slice/authSlice";

export interface UserDetails {
  id?: number | string;
  fake_id?: number;
  email?: string;
  phone?: string;
  username?: string;
  first_name?: string;
  last_name?: string;
  middle_name?: string;
  gender?: string;
  date_of_birth?: string;
  avatar?: string;
  avatar_url?: string;
  avatar_file_id?: number;
  current_country?: number;
  current_state?: number;
  current_city?: number;
  account_status?: string;
  has_role?: boolean;
  roles?: string[];
  last_login_at?: string;
  created_at?: string;
  updated_at?: string;
}

export function useAuth() {
  const dispatch = useAppDispatch();
  const authState = useAppSelector((state) => state.auth);

  const user = (authState.user || null) as UserDetails | null;
  const isAuthenticated = Boolean(user && user.id);
  const isHydrated = authState.userHydrated;
  const roles = user?.roles || [];

  const hasRole = (role: string) => {
    return roles.some((r) => r.toLowerCase() === role.toLowerCase());
  };

  const hasAnyRole = (...checkRoles: string[]) => {
    return checkRoles.some((role) => hasRole(role));
  };

  const setUser = (newUser: UserDetails | null) => {
    dispatch(updateAuthState({ user: newUser as any, userHydrated: true }));
  };

  return {
    user,
    isAuthenticated,
    isHydrated,
    roles,
    hasRole,
    hasAnyRole,
    setUser,
  };
}
