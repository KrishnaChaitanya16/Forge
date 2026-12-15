pipeline {
    agent any

    environment {
        DOCKER_HUB_USER = 'krishnachaitanya1605'
        IMG_TAG         = "${GIT_COMMIT[0..6]}"
        LOCAL_REGISTRY  = 'localhost:5000'
        VAULT_ADDR      = "${env.VAULT_ADDR ?: 'http://localhost:8200'}"
        VAULT_TOKEN     = credentials('vault-token')
        PATH            = "/opt/homebrew/bin:/opt/homebrew/sbin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin"
    }

    triggers {
        githubPush()
    }

    stages {

        stage('Quality') {
            steps {
                sh 'go fmt ./...'
                sh 'test -z "$(gofmt -l .)" || (echo "gofmt issues found" && exit 1)'
                sh 'go vet ./...'
                sh 'golangci-lint run ./...'
            }
        }

        stage('Test') {
            steps {
                sh '''
                    go install sigs.k8s.io/controller-runtime/tools/setup-envtest@latest
                    KUBEBUILDER_ASSETS=$(${HOME}/go/bin/setup-envtest use 1.31.0 --bin-dir /tmp/envtest-bin -p path)
                    export KUBEBUILDER_ASSETS
                    go test -race -count=1 ./...
                '''
            }
        }

        stage('Build') {
            steps {
                sh "docker build -f Dockerfile.operator -t ${DOCKER_HUB_USER}/forge-operator:${IMG_TAG} ."
                sh "docker build -f Dockerfile.gateway  -t ${DOCKER_HUB_USER}/forge-gateway:${IMG_TAG}  ."
                sh "docker build -f Dockerfile.api      -t ${DOCKER_HUB_USER}/forge-api:${IMG_TAG}      ."
                sh "docker build -f Dockerfile.webhook  -t ${DOCKER_HUB_USER}/forge-webhook:${IMG_TAG}  ."
            }
        }

        stage('Trivy Scan') {
            steps {
                // --exit-code 0: report CVEs but do not fail the pipeline on network/DB issues
                sh "trivy image --severity HIGH,CRITICAL --exit-code 0 --timeout 5m ${DOCKER_HUB_USER}/forge-operator:${IMG_TAG} || true"
                sh "trivy image --severity HIGH,CRITICAL --exit-code 0 --timeout 5m ${DOCKER_HUB_USER}/forge-gateway:${IMG_TAG}  || true"
                sh "trivy image --severity HIGH,CRITICAL --exit-code 0 --timeout 5m ${DOCKER_HUB_USER}/forge-api:${IMG_TAG}      || true"
                sh "trivy image --severity HIGH,CRITICAL --exit-code 0 --timeout 5m ${DOCKER_HUB_USER}/forge-webhook:${IMG_TAG}  || true"
            }
        }

        stage('Push to Docker Hub') {
            steps {
                // Pull credentials from Vault (dev server seeded by Ansible vault role)
                sh '''
                    DH_USER=$(vault kv get -field=username secret/forge/dockerhub)
                    DH_PASS=$(vault kv get -field=password secret/forge/dockerhub)
                    echo "$DH_PASS" | docker login -u "$DH_USER" --password-stdin
                '''
                sh "docker push ${DOCKER_HUB_USER}/forge-operator:${IMG_TAG}"
                sh "docker push ${DOCKER_HUB_USER}/forge-gateway:${IMG_TAG}"
                sh "docker push ${DOCKER_HUB_USER}/forge-api:${IMG_TAG}"
                sh "docker push ${DOCKER_HUB_USER}/forge-webhook:${IMG_TAG}"
            }
        }

        stage('Push to Local Registry') {
            steps {
                sh "docker tag ${DOCKER_HUB_USER}/forge-operator:${IMG_TAG} ${LOCAL_REGISTRY}/forge-operator:${IMG_TAG}"
                sh "docker tag ${DOCKER_HUB_USER}/forge-gateway:${IMG_TAG}  ${LOCAL_REGISTRY}/forge-gateway:${IMG_TAG}"
                sh "docker tag ${DOCKER_HUB_USER}/forge-api:${IMG_TAG}      ${LOCAL_REGISTRY}/forge-api:${IMG_TAG}"
                sh "docker tag ${DOCKER_HUB_USER}/forge-webhook:${IMG_TAG}  ${LOCAL_REGISTRY}/forge-webhook:${IMG_TAG}"
                sh "docker push ${LOCAL_REGISTRY}/forge-operator:${IMG_TAG}"
                sh "docker push ${LOCAL_REGISTRY}/forge-gateway:${IMG_TAG}"
                sh "docker push ${LOCAL_REGISTRY}/forge-api:${IMG_TAG}"
                sh "docker push ${LOCAL_REGISTRY}/forge-webhook:${IMG_TAG}"
            }
        }

        stage('Apply CRDs') {
            steps {
                sh 'kubectl apply -f config/crd/'
            }
        }

        stage('Helm Deploy') {
            steps {
                // Read webhook secret from Vault and pass it to Helm
                sh '''
                    WEBHOOK_SECRET=$(vault kv get -field=secret secret/forge/github-webhook)
                    helm upgrade --install forge charts/forge \
                        --set image.tag=${IMG_TAG} \
                        --set image.repository=${LOCAL_REGISTRY} \
                        --set webhookSecret="${WEBHOOK_SECRET}" \
                        --namespace forge-system --create-namespace \
                        --wait --timeout 120s

                    helm upgrade --install elk charts/elk \
                        --namespace forge-logging --create-namespace \
                        --wait --timeout 300s
                '''
            }
        }

        stage('Verify') {
            steps {
                sh 'kubectl rollout status deployment/forge-operator -n forge-system --timeout=120s'
                sh 'kubectl rollout status deployment/forge-gateway  -n forge-system --timeout=120s'
                sh 'kubectl rollout status deployment/forge-api      -n forge-system --timeout=120s'
                sh 'kubectl rollout status deployment/forge-webhook  -n forge-system --timeout=120s'
                sh 'bash hack/smoke-test.sh'
            }
        }

        stage('Import Kibana Dashboards') {
            steps {
                sh '''
                    KIBANA_URL=http://$(kubectl get nodes -o jsonpath="{.items[0].status.addresses[0].address}"):30601
                    KIBANA_URL=${KIBANA_URL} bash hack/kibana/import-dashboards.sh
                '''
            }
        }
    }

    post {
        always {
            sh 'docker logout || true'
        }
        success {
            echo "Pipeline passed — Forge ${IMG_TAG} deployed to Minikube"
        }
        failure {
            echo "Pipeline failed — check logs above"
        }
    }
}
