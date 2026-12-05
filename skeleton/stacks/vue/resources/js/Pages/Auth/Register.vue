<script setup>
import { Link, useForm } from "@inertiajs/vue3";
import AppLayout from "../../Layouts/AppLayout.vue";

const form = useForm({ name: "", email: "", password: "", password_confirmation: "" });
const submit = () => form.post("/register", { onFinish: () => form.reset("password", "password_confirmation") });
</script>

<template>
  <AppLayout title="Register">
    <main class="card">
      <h1>Create an account</h1>
      <p class="lead">It takes a few seconds.</p>
      <form @submit.prevent="submit">
        <label class="field">
          Name
          <input v-model="form.name" required autofocus autocomplete="name" />
          <p v-if="form.errors.name" class="error">{{ form.errors.name }}</p>
        </label>
        <label class="field">
          Email
          <input type="email" v-model="form.email" required autocomplete="username" />
          <p v-if="form.errors.email" class="error">{{ form.errors.email }}</p>
        </label>
        <label class="field">
          Password
          <input type="password" v-model="form.password" required minlength="8" autocomplete="new-password" />
          <p v-if="form.errors.password" class="error">{{ form.errors.password }}</p>
        </label>
        <label class="field">
          Confirm password
          <input type="password" v-model="form.password_confirmation" required autocomplete="new-password" />
        </label>
        <div class="actions">
          <Link href="/login">Already registered?</Link>
          <button class="button" :disabled="form.processing">Register</button>
        </div>
      </form>
    </main>
  </AppLayout>
</template>
