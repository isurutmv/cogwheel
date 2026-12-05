import { Link, useForm } from "@inertiajs/react";
import AppLayout from "../../Layouts/AppLayout";

export default function VerifyEmail({ email }) {
  const form = useForm({});
  return (
    <AppLayout title="Verify your email">
      <main className="card">
        <h1>Verify your email</h1>
        <p className="lead">
          Thanks for signing up! We sent a link to <strong>{email}</strong>. Click it to confirm the address. No email? We'll send another.
        </p>
        <div className="actions">
          <button className="button" disabled={form.processing} onClick={() => form.post("/email/verification-notification")}>
            Resend the link
          </button>
          <Link href="/logout" method="post" as="button" className="link-button">
            Log out
          </Link>
        </div>
      </main>
    </AppLayout>
  );
}
