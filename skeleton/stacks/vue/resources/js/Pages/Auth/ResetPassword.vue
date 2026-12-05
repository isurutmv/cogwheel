<script setup>
import { useForm } from "@inertiajs/vue3";
import AppLayout from "../../Layouts/AppLayout.vue";

const props = defineProps({ token: String, email: String });
const form = useForm({ token: props.token, email: props.email, password: "", password_confirmation: "" });
const submit = () => form.post("/reset-password", { onFinish: () => form.reset("password", "password_confirmation") });
</script>

<template>
  <AppLayout title="Choose a new password">
    <main class="card">
      <h1>Choose a new password</h1>
      <form @submit.prevent="submit">
        <label class="field">
          Email
          <input type="email" v-model="form.email" required autocomplete="username" />
          <p v-if="form.errors.email" class="error">{{ form.errors.email }}</p>
        </label>
        <label class="field">
          New password
          <input type="password" v-model="form.password" required minlength="8" autofocus autocomplete="new-password" />
          <p v-if="form.errors.password" class="error">{{ form.errors.password }}</p>
        </label>
        <label class="field">
          Confirm password
          <input type="password" v-model="form.password_confirmation" required autocomplete="new-password" />
        </label>
        <div class="actions">
          <span />
          <button class="button" :disabled="form.processing">Reset password</button>
        </div>
      </form>
    </main>
  </AppLayout>
</template>
