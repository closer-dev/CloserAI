import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api, ApiError, patch, post } from "./client";
import { replaceSession } from "./session";

export type Role = "owner" | "operator";

export interface User {
  id: string;
  tenant_id: string;
  email: string;
  name: string;
  role: Role;
  email_verified: boolean;
  is_active: boolean;
  created_at: string;
}

export interface Tenant {
  id: string;
  name: string;
  plan: string;
  created_at: string;
}

export interface LoginInput {
  email: string;
  password: string;
}

export interface RegisterInput extends LoginInput {
  company_name: string;
  name: string;
}

export interface CreateUserInput extends LoginInput {
  name: string;
  role: Role;
}

const meKey = ["me"];

// useMe возвращает текущего пользователя или null, если он не вошёл.
export function useMe() {
  return useQuery({
    queryKey: meKey,
    queryFn: async () => {
      try {
        return await api<User>("/me");
      } catch (e) {
        if (e instanceof ApiError && e.status === 401) return null;
        throw e;
      }
    },
    staleTime: 5 * 60_000,
  });
}

export function useTenant() {
  return useQuery({ queryKey: ["tenant"], queryFn: () => api<Tenant>("/tenant") });
}

function useSessionMutation<I>(path: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (input: I) => post<User>(path, input),
    onSuccess: (user) => {
      replaceSession(qc, user);
    },
  });
}

export const useLogin = () => useSessionMutation<LoginInput>("/auth/login");
export const useRegister = () => useSessionMutation<RegisterInput>("/auth/register");

export function useLogout() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: () => post<void>("/auth/logout"),
    onSuccess: () => {
      replaceSession(qc, null);
    },
  });
}

export function useVerifyEmail() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (code: string) => post<User>("/auth/verify", { code }),
    onSuccess: (user) => qc.setQueryData(meKey, user),
  });
}

export function useResendCode() {
  return useMutation({ mutationFn: () => post<void>("/auth/resend") });
}

export function useUsers(enabled = true) {
  return useQuery({ queryKey: ["users"], queryFn: () => api<User[]>("/users"), enabled });
}

export function useCreateUser() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (input: CreateUserInput) => post<User>("/users", input),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["users"] }),
  });
}

export function useUpdateUser() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ id, ...input }: { id: string; role?: Role; is_active?: boolean }) => patch<User>(`/users/${id}`, input),
    onSuccess: (user) => {
      const me = qc.getQueryData<User | null>(meKey);
      if (me?.id === user.id) {
        replaceSession(qc, null);
      } else {
        void qc.invalidateQueries({ queryKey: ["users"] });
      }
    },
  });
}

export function useLogoutAll() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: () => post<void>("/auth/logout-all"),
    onSuccess: () => {
      replaceSession(qc, null);
    },
  });
}

export function useChangePassword() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (input: { current_password: string; new_password: string }) => post<void>("/auth/password/change", input),
    onSuccess: () => replaceSession(qc, null),
  });
}
