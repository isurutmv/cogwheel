<script setup>
import { Head, Link, usePage } from "@inertiajs/vue3";

// The page shell: top links and the flash message (shared props from
// InertiaServiceProvider).
defineProps({ title: String });
const page = usePage();
</script>

<template>
  <Head :title="title" />
  <nav class="top-nav">
    <template v-if="page.props.auth.user">
      <Link href="/dashboard">Dashboard</Link>
      <Link href="/logout" method="post" as="button" class="link-button">Log out</Link>
    </template>
    <template v-else>
      <Link href="/login">Log in</Link>
      <Link href="/register">Register</Link>
    </template>
  </nav>
  <div v-if="page.props.flash.status" class="flash" role="status">{{ page.props.flash.status }}</div>
  <slot />
</template>
