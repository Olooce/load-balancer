 ---

### 1. Build Script (`build.sh`)

**Example Run**:

```bash
./scripts/build.sh
```

**Description**: This command compiles the load balancer to `bin/load-balancer`. It can be run from any directory.

---

### 2. Dependency Installation Script (`install_deps.sh`)

**Example Run**:

```bash
./scripts/install_deps.sh
```

**Description**: This command tidies the module files and downloads all Go dependencies.

---

### 3. Load Testing Script (`load_test.sh`)

**Example Run**:

```bash
./scripts/load_test.sh -n 1000 -v 1 -u http://localhost:8080 -w 500
```

**Description**:

- `-n 1000` sets the number of requests to 1000.
- `-v 1` enables verbose output, showing HTTP status codes.
- `-u http://localhost:8080` specifies the URL of the load balancer.
- `-w 500` waits 500 milliseconds after every 1000 requests.

---

### 4. Test Script (`run_tests.sh`)

**Example Run**:

```bash
./scripts/run_tests.sh
```

**Description**: This command runs all unit and integration tests with the race detector enabled.

---

### 5. Start Servers and Load Balancer (`run.sh`)

**Example Run**:

```bash
./scripts/run.sh
```

**Description**: This command starts the example servers and load balancer, and stops all of them when interrupted
(Ctrl+C) or when any one exits. Extra arguments are passed to the load balancer, e.g.
`./scripts/run.sh -config configs/load-balancer.yaml`.

---

### 6. Update Dependencies Script (`update_deps.sh`)

**Example Run**:

```bash
./scripts/update_deps.sh
```

**Description**: This command updates all Go dependencies to their latest versions, tidies module files, and verifies
dependencies. Make sure you are in the root directory of the project when running this.

---
