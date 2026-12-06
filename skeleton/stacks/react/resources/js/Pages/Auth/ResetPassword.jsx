import { useForm } from "@inertiajs/react";
import AppLayout from "../../Layouts/AppLayout";

export default function ResetPassword({ token, email }) {
  const form = useForm({ token, email, password: "", password_confirmation: "" });
  const submit = (e) => {
    e.preventDefault();
    form.post("/reset-password", { onFinish: () => form.reset("password", "password_confirmation") });
  };
  return (
    <AppLayout title="Choose a new password">
      <main className="card">
        <h1>Choose a new password</h1>
        <form onSubmit={submit}>
          <label className="field">
            Email
            <input type="email" value={form.data.email} onChange={(e) => form.setData("email", e.target.value)} required autoComplete="username" />
            {form.errors.email && <p className="error">{form.errors.email}</p>}
          </label>
          <label className="field">
            New password
            <input type="password" value={form.data.password} onChange={(e) => form.setData("password", e.target.value)} required minLength={8} autoFocus autoComplete="new-password" />
            {form.errors.password && <p className="error">{form.errors.password}</p>}
          </label>
          <label className="field">
            Confirm password
            <input type="password" value={form.data.password_confirmation} onChange={(e) => form.setData("password_confirmation", e.target.value)} required autoComplete="new-password" />
          </label>
          <div className="actions">
            <span />
            <button className="button" disabled={form.processing}>Reset password</button>
          </div>
        </form>
      </main>
    </AppLayout>
  );
}
