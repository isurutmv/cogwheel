<script setup>
import { onMounted, onUnmounted } from "vue";
import { router, useForm, usePage } from "@inertiajs/vue3";
import AppLayout from "../Layouts/AppLayout.vue";

// The demo page: notes saved through Inertia forms, refreshed live in every
// open tab by broadcasting (window.CogwheelEcho comes from /broadcasting/client.js).
defineProps({ notes: Array });
const page = usePage();
const form = useForm({ body: "" });
let echo;

onMounted(() => {
  if (!window.CogwheelEcho) return;
  echo = new window.CogwheelEcho({ key: page.props.broadcastKey });
  echo.private(`users.${page.props.auth.user.id}`).listen("NotesChanged", () => router.reload({ only: ["notes"] }));
});
onUnmounted(() => echo && echo.disconnect());

const add = () => form.post("/notes", { preserveScroll: true, onSuccess: () => form.reset() });
const remove = (note) => {
  if (confirm("Delete this note?")) router.delete(`/notes/${note.id}`, { preserveScroll: true });
};
</script>

<template>
  <AppLayout title="Dashboard">
    <main class="card wide">
      <h1>Dashboard</h1>
      <p class="lead">
        You're logged in as <strong>{{ page.props.auth.user.name }}</strong> ({{ page.props.auth.user.email }}).
      </p>
      <form class="note-form" @submit.prevent="add">
        <input v-model="form.body" placeholder="Write a note…" maxlength="500" aria-label="New note" />
        <button class="button" :disabled="form.processing">Add</button>
      </form>
      <p v-if="form.errors.body" class="error">{{ form.errors.body }}</p>
      <ul class="notes">
        <li v-for="note in notes" :key="note.id">
          <span>{{ note.body }}</span>
          <button class="link-button" @click="remove(note)">Delete</button>
        </li>
        <li v-if="notes.length === 0" class="empty">No notes yet.</li>
      </ul>
      <p class="hint">Open this page in another tab: new notes show up there too.</p>
    </main>
  </AppLayout>
</template>
