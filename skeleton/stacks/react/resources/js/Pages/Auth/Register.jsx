import { Link, useForm } from "@inertiajs/react";
import AppLayout from "../../Layouts/AppLayout";

export default function Register() {
  const form = useForm({ name: "", email: "", password: "", password_confirmation: "" });
  const submit = (e) => {
    e.preventDefault();
    form.post("/register", { onFinish: () => form.reset("password", "password_confirmation") });
  };
  const field = (name, label, props = {}) => (
    <label className="field">
      {label}
      <input value={form.data[name]} onChange={(e) => form.setData(name, e.target.value)} {...props} />
      {form.errors[name] && <p className="error">{form.errors[name]}</p>}
    </label>
  );
  return (
    <AppLayout title="Register">
      <main className="card">
        <h1>Create an account</h1>
        <p className="lead">It takes a few seconds.</p>
        <form onSubmit={submit}>
          {field("name", "Name", { required: true, autoFocus: true, autoComplete: "name" })}
          {field("email", "Email", { type: "email", required: true, autoComplete: "username" })}
          {field("password", "Password", { type: "password", required: true, minLength: 8, autoComplete: "new-password" })}
          {field("password_confirmation", "Confirm password", { type: "password", required: true, autoComplete: "new-password" })}
          <div className="actions">
            <Link href="/login">Already registered?</Link>
            <button className="button" disabled={form.processing}>Register</button>
          </div>
        </form>
      </main>
    </AppLayout>
  );
}
