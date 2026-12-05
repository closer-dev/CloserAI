import { Suspense } from "react";
import VerifyEmailPage from "../../views/VerifyEmailPage";
import { SessionStatus } from "../../components/RequireAuth";

export const metadata = { title: "Подтверждение почты" };

export default function Page() {
  return <Suspense fallback={<SessionStatus />}><VerifyEmailPage /></Suspense>;
}
