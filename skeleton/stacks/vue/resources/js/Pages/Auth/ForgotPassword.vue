<script setup>
import { Link, useForm } from "@inertiajs/vue3";
import AppLayout from "../../Layouts/AppLayout.vue";

const form = useForm({ email: "" });
</script>

<template>
  <AppLayout title="Forgot your password?">
    <main class="card">
      <h1>Forgot your password?</h1>
      <p class="lead">Enter your email address and we'll send you a link to choose a new one.</p>
      <form @submit.prevent="form.post('/forgot-password')">
        <label class="field">
          Email
          <input type="email" v-model="form.email" required autofocus autocomplete="username" />
          <p v-if="form.errors.email" class="error">{{ form.errors.email }}</p>
        </label>
        <div class="actions">
          <Link href="/login">Back to log in</Link>
          <button class="button" :disabled="form.processing">Email reset link</button>
        </div>
      </form>
    </main>
  </AppLayout>
</template>
