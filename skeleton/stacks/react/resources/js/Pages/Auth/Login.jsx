import { Link, useForm } from "@inertiajs/react";
import AppLayout from "../../Layouts/AppLayout";

export default function Login() {
  const form = useForm({ email: "", password: "", remember: false });
  const submit = (e) => {
    e.preventDefault();
    form.post("/login", { onFinish: () => form.reset("password") });
  };
  return (
    <AppLayout title="Log in">
      <main className="card">
        <h1>Log in</h1>
        <p className="lead">Welcome back.</p>
        <form onSubmit={submit}>
          <label className="field">
            Email
            <input type="email" value={form.data.email} onChange={(e) => form.setData("email", e.target.value)} required autoFocus autoComplete="username" />
            {form.errors.email && <p className="error">{form.errors.email}</p>}
          </label>
          <label className="field">
            Password
            <input type="password" value={form.data.password} onChange={(e) => form.setData("password", e.target.value)} required autoComplete="current-password" />
            {form.errors.password && <p className="error">{form.errors.password}</p>}
          </label>
          <label className="check">
            <input type="checkbox" checked={form.data.remember} onChange={(e) => form.setData("remember", e.target.checked)} /> Remember me
          </label>
          <div className="actions">
            <Link href="/forgot-password">Forgot your password?</Link>
            <button className="button" disabled={form.processing}>Log in</button>
          </div>
        </form>
        <p className="lead">
          New here? <Link href="/register">Create an account</Link>
        </p>
      </main>
    </AppLayout>
  );
}
