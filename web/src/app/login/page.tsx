import { Suspense } from "react";
import LoginPage from "../../views/LoginPage";
import { SessionStatus } from "../../components/RequireAuth";

export const metadata = { title: "Вход" };

export default function Page() {
  return <Suspense fallback={<SessionStatus />}><LoginPage /></Suspense>;
}
