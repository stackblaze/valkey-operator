/*
Copyright 2024 chideat.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package failover

import (
	"context"
	"errors"
	"testing"

	"github.com/chideat/valkey-operator/api/v1alpha1"
	"github.com/chideat/valkey-operator/internal/builder/failoverbuilder"
	"github.com/chideat/valkey-operator/internal/testutil"
	"github.com/chideat/valkey-operator/pkg/kubernetes/clientset/mocks"
	"github.com/chideat/valkey-operator/pkg/types"
	"github.com/go-logr/logr"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	kerrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

// sentinelInst is a failover instance that owns its Sentinel.
type sentinelInst struct {
	*testutil.FakeFailoverInstance
}

func (sentinelInst) IsBindedSentinel() bool { return true }

// unreachableMonitor is a sentinel monitor with no sentinel to talk to.
type unreachableMonitor struct {
	types.FailoverMonitor
	configured int
}

func (*unreachableMonitor) Policy() v1alpha1.FailoverPolicy { return v1alpha1.SentinelFailoverPolicy }
func (m *unreachableMonitor) UpdateConfig(context.Context, map[string]string) error {
	m.configured++
	return errors.New("no usable sentinel node")
}

// Turning a running replica instance into a failover one adds Sentinels that
// don't exist yet. The engine must create them, not retry configuring them.
func TestIsConfigChangedCreatesMissingSentinel(t *testing.T) {
	notFound := kerrors.NewNotFound(schema.GroupResource{Resource: "sentinels"}, "cache")
	tests := []struct {
		name           string
		sentinel       *v1alpha1.Sentinel
		getErr         error
		wantEnsure     bool
		wantConfigured int
	}{
		{name: "sentinel not created yet", getErr: notFound, wantEnsure: true},
		{name: "sentinel created, pods not up yet", sentinel: &v1alpha1.Sentinel{}, wantConfigured: 1},
		{name: "sentinel lookup failed", getErr: errors.New("api timeout")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			mon := &unreachableMonitor{}
			inst := sentinelInst{testutil.NewFakeFailoverInstance(&v1alpha1.Failover{
				ObjectMeta: metav1.ObjectMeta{Name: "cache", Namespace: "default"},
				Spec:       v1alpha1.FailoverSpec{Sentinel: &v1alpha1.SentinelSettings{}},
			}).WithMonitor(mon)}

			cm, err := failoverbuilder.GenerateConfigMap(inst)
			require.NoError(t, err)
			clientMock := &mocks.ClientSet{}
			clientMock.On("GetConfigMap", ctx, "default", cm.GetName()).Return(cm, nil)
			clientMock.On("GetSentinel", ctx, "default", "cache").Return(tt.sentinel, tt.getErr)

			res := (&RuleEngine{client: clientMock, logger: logr.Discard()}).isConfigChanged(ctx, inst, logr.Discard())
			require.NotNil(t, res)
			assert.Equal(t, tt.wantEnsure, res.NextCommand() == CommandEnsureResource)
			assert.Equal(t, tt.wantConfigured, mon.configured)
		})
	}
}
