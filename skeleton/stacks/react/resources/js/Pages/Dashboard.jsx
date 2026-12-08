import { router, useForm, usePage } from "@inertiajs/react";
import { useEffect } from "react";
import AppLayout from "../Layouts/AppLayout";

// The demo page: notes saved through Inertia forms, refreshed live in every
// open tab by broadcasting (window.CogwheelEcho comes from /broadcasting/client.js).
export default function Dashboard({ notes }) {
  const { auth, broadcastKey } = usePage().props;
  const form = useForm({ body: "" });

  useEffect(() => {
    if (!window.CogwheelEcho) return;
    const echo = new window.CogwheelEcho({ key: broadcastKey });
    echo.private(`users.${auth.user.id}`).listen("NotesChanged", () => router.reload({ only: ["notes"] }));
    return () => echo.disconnect();
  }, [auth.user.id, broadcastKey]);

  const add = (e) => {
    e.preventDefault();
    form.post("/notes", { preserveScroll: true, onSuccess: () => form.reset() });
  };
  const remove = (note) => {
    if (confirm("Delete this note?")) router.delete(`/notes/${note.id}`, { preserveScroll: true });
  };

  return (
    <AppLayout title="Dashboard">
      <main className="card wide">
        <h1>Dashboard</h1>
        <p className="lead">
          You're logged in as <strong>{auth.user.name}</strong> ({auth.user.email}).
        </p>
        <form className="note-form" onSubmit={add}>
          <input value={form.data.body} onChange={(e) => form.setData("body", e.target.value)} placeholder="Write a note…" maxLength={500} aria-label="New note" />
          <button className="button" disabled={form.processing}>Add</button>
        </form>
        {form.errors.body && <p className="error">{form.errors.body}</p>}
        <ul className="notes">
          {notes.map((note) => (
            <li key={note.id}>
              <span>{note.body}</span>
              <button className="link-button" onClick={() => remove(note)}>Delete</button>
            </li>
          ))}
          {notes.length === 0 && <li className="empty">No notes yet.</li>}
        </ul>
        <p className="hint">Open this page in another tab: new notes show up there too.</p>
      </main>
    </AppLayout>
  );
}
