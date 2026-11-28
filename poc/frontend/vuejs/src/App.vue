<script setup lang="ts">
import { onMounted, ref } from 'vue'

const todoInput = ref('')
const todos = ref<string[]>([])
const ip = ref('')

onMounted(() => {
  fetch('https://httpbin.org/anything')
    .then((res) => res.json())
    .then((data) => (ip.value = data.origin))
})

function addTodo() {
  todos.value.push(todoInput.value)
  todoInput.value = ''
}

function removeTodo(index: number) {
  todos.value.splice(index, 1)
}
</script>

<template>
  <h1 class="font-bold text-5xl">TODO</h1>
  <p>My awesome TODO app for the AREA POC!</p>

  <br />

  <ul class="list-disc mx-7">
    <div v-for="(todo, index) in todos" :key="index" class="flex flex-row gap-2">
      <li>{{ todo }}</li>
      <button class="border-2 px-2" @click="removeTodo(index)">Remove</button>
    </div>
  </ul>

  <br />

  <div>
    <input
      class="border-2"
      type="text"
      v-model="todoInput"
      @keyup.enter="addTodo"
      placeholder="Enter your TODO here!"
    />
    <button class="border-2 px-2" @click="addTodo">Add</button>
  </div>

  <footer>
    <h4>IP: {{ ip }}</h4>
  </footer>
</template>
