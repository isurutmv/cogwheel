import { Link, useForm } from "@inertiajs/react";
import AppLayout from "../../Layouts/AppLayout";

export default function ForgotPassword() {
  const form = useForm({ email: "" });
  const submit = (e) => {
    e.preventDefault();
    form.post("/forgot-password");
  };
  return (
    <AppLayout title="Forgot your password?">
      <main className="card">
        <h1>Forgot your password?</h1>
        <p className="lead">Enter your email address and we'll send you a link to choose a new one.</p>
        <form onSubmit={submit}>
          <label className="field">
            Email
            <input type="email" value={form.data.email} onChange={(e) => form.setData("email", e.target.value)} required autoFocus autoComplete="username" />
            {form.errors.email && <p className="error">{form.errors.email}</p>}
          </label>
          <div className="actions">
            <Link href="/login">Back to log in</Link>
            <button className="button" disabled={form.processing}>Email reset link</button>
          </div>
        </form>
      </main>
    </AppLayout>
  );
}
