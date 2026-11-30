import { StatusBar } from 'expo-status-bar';
import { useEffect, useState } from 'react';
import { Pressable, StyleSheet, Text, TextInput, View } from 'react-native';

export default function App() {
  const [todoInput, setTodoInput] = useState('');
  const [todos, setTodos] = useState<string[]>([]);
  const [ip, setIp] = useState('');

  useEffect(() => {
    fetch('https://httpbin.org/anything')
      .then((res) => res.json())
      .then((data) => setIp(data.origin));
  }, []);

  function addTodo() {
    setTodos([...todos, todoInput]);
    setTodoInput('');
  }

  function removeTodo(index: number) {
    setTodos(todos.filter((_, i) => i !== index));
  }

  return (
    <View style={styles.container}>
      <Text style={styles.title}>TODO</Text>
      <Text>My awesome TODO app for the AREA POC!</Text>

      <View style={styles.list}>
        {todos.map((todo, index) => (
          <View key={index} style={styles.todoRow}>
            <Text>• {todo}</Text>
            <Pressable style={styles.button} onPress={() => removeTodo(index)}>
              <Text>Remove</Text>
            </Pressable>
          </View>
        ))}
      </View>

      <View style={styles.form}>
        <TextInput
          style={styles.input}
          value={todoInput}
          onChangeText={setTodoInput}
          onSubmitEditing={addTodo}
          placeholder="Enter your TODO here!"
        />
        <Pressable style={styles.button} onPress={addTodo}>
          <Text>Add</Text>
        </Pressable>
      </View>

      <View style={styles.footer}>
        <Text style={styles.footerText}>IP: {ip}</Text>
      </View>

      <StatusBar style="auto" />
    </View>
  );
}

const styles = StyleSheet.create({
  container: {
    flex: 1,
    backgroundColor: '#fff',
    padding: 16,
    gap: 16,
    paddingTop: 64,
  },
  title: {
    fontSize: 48,
    fontWeight: 'bold',
  },
  list: {
    gap: 8,
  },
  todoRow: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 8,
  },
  form: {
    flexDirection: 'row',
    gap: 8,
  },
  input: {
    flex: 1,
    borderWidth: 2,
    borderColor: '#000',
    paddingVertical: 4,
    paddingHorizontal: 8,
  },
  button: {
    borderWidth: 2,
    borderColor: '#000',
    paddingVertical: 4,
    paddingHorizontal: 8,
    alignSelf: 'center',
  },
  footer: {
    marginTop: 'auto',
  },
  footerText: {
    fontWeight: 'bold',
  },
});
