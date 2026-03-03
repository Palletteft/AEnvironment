from sandbox_base import Sandbox

sandbox = Sandbox.create()  # Needs SANDBOX_API_KEY environment variable
result = sandbox.commands.run('echo "Hello from E2B Sandbox!"')
print(result.stdout)
