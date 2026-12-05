<script setup>
import { Link, useForm } from "@inertiajs/vue3";
import AppLayout from "../../Layouts/AppLayout.vue";

const form = useForm({ email: "", password: "", remember: false });
const submit = () => form.post("/login", { onFinish: () => form.reset("password") });
</script>

<template>
  <AppLayout title="Log in">
    <main class="card">
      <h1>Log in</h1>
      <p class="lead">Welcome back.</p>
      <form @submit.prevent="submit">
        <label class="field">
          Email
          <input type="email" v-model="form.email" required autofocus autocomplete="username" />
          <p v-if="form.errors.email" class="error">{{ form.errors.email }}</p>
        </label>
        <label class="field">
          Password
          <input type="password" v-model="form.password" required autocomplete="current-password" />
          <p v-if="form.errors.password" class="error">{{ form.errors.password }}</p>
        </label>
        <label class="check"><input type="checkbox" v-model="form.remember" /> Remember me</label>
        <div class="actions">
          <Link href="/forgot-password">Forgot your password?</Link>
          <button class="button" :disabled="form.processing">Log in</button>
        </div>
      </form>
      <p class="lead">New here? <Link href="/register">Create an account</Link></p>
    </main>
  </AppLayout>
</template>
