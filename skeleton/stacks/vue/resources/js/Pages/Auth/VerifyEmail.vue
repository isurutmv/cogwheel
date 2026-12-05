<script setup>
import { Link, useForm } from "@inertiajs/vue3";
import AppLayout from "../../Layouts/AppLayout.vue";

defineProps({ email: String });
const form = useForm({});
</script>

<template>
  <AppLayout title="Verify your email">
    <main class="card">
      <h1>Verify your email</h1>
      <p class="lead">
        Thanks for signing up! We sent a link to <strong>{{ email }}</strong>. Click it to confirm the address. No email? We'll send another.
      </p>
      <div class="actions">
        <button class="button" :disabled="form.processing" @click="form.post('/email/verification-notification')">Resend the link</button>
        <Link href="/logout" method="post" as="button" class="link-button">Log out</Link>
      </div>
    </main>
  </AppLayout>
</template>
